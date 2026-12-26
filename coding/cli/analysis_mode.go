package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/resolvepath"
	"github.com/Pi-in-Go/PiG/internal/text"
)

const analysisUsage = `hiro analysis [--model provider/id] [--skill source:name] [--tools LIST] ROOT [QUESTION]
hiro analysis [--tools LIST] --tool NAME [--args JSON] ROOT

ROOT 是只读样本目录。工具路径相对于 ROOT，不提供 Shell。
--tools 以逗号分隔，仅替换本次会话的工具列表。
--tool 仅调用一次本地工具，不启动模型。省略 --args 时使用 {}。
缓存和产物 ID 仅在同一会话内可用。单次调用需保留结果时请使用 save_report。
--skill 手动调用已启用的 Skill。模型首次接收片段前会请求确认。
省略问题进入交互模式。可用 /tools、/skills、/skill 来源:名称 [问题]、/exit。

hiro analysis --tool binary_info --args '{"path":"program"}' ./samples
hiro analysis --skill builtin:log-analysis ./samples "检查 app.log 的异常时间线"
`

type analysisArgs struct {
	model, skill, tool, params string
	root, question             string
	tools                      []string
}

func (a *analysisArgs) parse(args []string) error {
	fs := flag.NewFlagSet("analysis", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.model, "model", "", "")
	fs.StringVar(&a.skill, "skill", "", "")
	fs.StringVar(&a.tool, "tool", "", "")
	fs.StringVar(&a.params, "args", "", "")
	fs.Func("tools", "", func(value string) error {
		a.tools = []string{}
		if value != "" {
			for _, name := range strings.Split(value, ",") {
				a.tools = append(a.tools, strings.TrimSpace(name))
			}
		}
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	var blank string
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "tools" && strings.TrimSpace(f.Value.String()) == "" {
			blank = f.Name
		}
	})
	if blank != "" {
		return fmt.Errorf("--%s 不能为空", blank)
	}
	if fs.NArg() < 1 || fs.NArg() > 2 || strings.TrimSpace(fs.Arg(0)) == "" || strings.HasPrefix(fs.Arg(1), "--") {
		return errors.New("选项应位于样本目录前，包含空格的问题请加引号")
	}
	a.root, a.question = fs.Arg(0), fs.Arg(1)
	if a.model != "" {
		provider, id, _ := strings.Cut(a.model, "/")
		if provider == "" || id == "" {
			return errors.New("--model 需要 provider/id")
		}
	}
	if a.tool != "" {
		if a.question != "" || a.skill != "" || a.model != "" {
			return errors.New("--tool 仅限离线工具调用，请移除问题、--skill 和 --model")
		}
		if a.tool == "cache_result" || a.tool == "read_artifact" {
			return fmt.Errorf("%s 需要同一会话内的产物 ID。请在交互分析中使用缓存，或用 --tool save_report 保存具名报告", a.tool)
		}
		if a.params == "" {
			a.params = "{}"
		}
	} else if a.params != "" {
		return errors.New("--args 需要 --tool")
	}
	return nil
}

func runAnalysisCommand(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	var a analysisArgs
	if err := a.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, analysisUsage)
			return 0
		}
		fmt.Fprintln(stderr, analysisText(err.Error()))
		fmt.Fprint(stderr, analysisUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ui := &analysisConsole{in: bufio.NewScanner(stdin), out: stdout, err: stderr}
	if err := a.run(ctx, cwd, ui); err != nil {
		fmt.Fprintln(stderr, "hiro analysis:", analysisText(err.Error()))
		return 1
	}
	return 0
}

// Check the nearest existing parent before a first run creates any settings
// directories. This includes an agent directory reached through a symlink.
func analysisAgentDir(samples string) (string, error) {
	root, err := filepath.EvalSymlinks(samples)
	if err != nil {
		return "", err
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path, err := filepath.EvalSymlinks(home); err == nil && resolvepath.PathsEqual(root, path) {
			return "", errors.New("请选择比主目录更具体的样本目录")
		}
	}
	configured, err := codingagent.ResolveAgentDir()
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(configured)
	if err != nil {
		return "", err
	}
	for parent := dir; ; parent = filepath.Dir(parent) {
		path, err := filepath.EvalSymlinks(parent)
		if errors.Is(err, os.ErrNotExist) && parent != filepath.Dir(parent) {
			continue
		}
		if err != nil {
			return "", err
		}
		if resolvepath.IsPathWithin(root, path) {
			return "", errors.New("样本目录不能包含 hiro 配置目录")
		}
		return dir, os.MkdirAll(dir, 0700)
	}
}

func (a analysisArgs) run(ctx context.Context, cwd string, ui *analysisConsole) error {
	dir, err := analysisAgentDir(a.root)
	if err != nil {
		return err
	}
	sm := codingagent.NewSettingsManagerWithProjectTrust(cwd, dir, false)
	cfg, err := sm.GetAnalysisConfig()
	if err != nil {
		return err
	}
	if a.tools != nil {
		cfg.Tools = a.tools
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	opts := runner.Options{
		Search: builtin.ToolMatcher(),
		Root:   a.root, Config: cfg, UI: ui,
		Skills: analysis.SkillCatalog{AgentDir: dir, ProjectDir: cwd},
	}
	// The offline path never opens credentials, creates a model runtime or
	// loads the coding session's extensions, resources and tools.
	if a.tool == "" {
		trusted := false
		services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{
			CWD: cwd, AgentDir: dir, ProjectTrusted: &trusted, SettingsManager: sm, ModelRuntimeSignal: ctx,
		})
		if err != nil {
			return err
		}
		defer services.Close()
		if err := setAnalysisModel(&opts, services, a.model); err != nil {
			return err
		}
	}
	session, err := runner.New(opts)
	if err != nil {
		return err
	}
	defer session.Close()
	if a.tool != "" {
		result, err := session.Local(ctx, a.tool, json.RawMessage(a.params))
		if err != nil {
			return err
		}
		if a.tool == "save_report" {
			fmt.Fprintln(ui.err, "报告目录", analysisText(session.Reports))
		}
		_, err = fmt.Fprintln(ui.out, analysisText(result))
		return err
	}
	fmt.Fprintln(ui.err, "报告目录", analysisText(session.Reports))
	if a.question != "" {
		return ui.turn(ctx, session, a.question, a.skill)
	}
	return ui.chat(ctx, session, opts.Skills, a.skill)
}

func setAnalysisModel(opts *runner.Options, services *coding.AgentSessionServices, selected string) error {
	rt, settings := services.ModelRuntime(), services.Settings()
	provider, id, _ := strings.Cut(selected, "/")
	if selected == "" {
		catalog := newLazyStartupModelRuntime(rt.RuntimeModels, rt.HasConfiguredAuth, rt.AvailableRuntimeModels)
		model, err := findInitialModel(catalog, settings.DefaultProvider, settings.DefaultModel)
		if err != nil || model == nil {
			return err // A model-less session can still list skills and tools.
		}
		provider, id = model.Provider, model.ID
	}
	opts.Runtime, opts.Model = rt, rt.GetModel(provider, id)
	if opts.Model == nil {
		return fmt.Errorf("找不到模型 %s/%s", provider, id)
	}
	level := settings.ModelThinkingLevels[provider+"/"+id]
	if level == "" {
		level = settings.DefaultThinkingLevel
	}
	if level == "" {
		level = string(opts.Model.Capabilities.DefaultThinking)
	}
	if level == "" {
		level = codingagent.DefaultThinkingLevel
	}
	opts.Thinking = ai.ClampThinkingLevel(opts.Model, ai.ModelThinkingLevel(level))
	return nil
}

type analysisConsole struct {
	in  *bufio.Scanner
	out io.Writer
	err io.Writer
}

// Sample names, model replies and errors may all include terminal controls.
func analysisText(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, text.StripANSIString(s))
}

func (ui *analysisConsole) line(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// An interrupt while blocked on stdin terminates this CLI session.
	done := make(chan bool, 1)
	go func() { done <- ui.in.Scan() }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case ok := <-done:
		if ok {
			return strings.TrimSpace(ui.in.Text()), ctx.Err()
		}
		if err := ui.in.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
}

func (ui *analysisConsole) Confirm(ctx context.Context, title, message string) (bool, error) {
	fmt.Fprintln(ui.err, analysisText(title))
	fmt.Fprintln(ui.err, analysisText(message))
	fmt.Fprint(ui.err, "输入 yes 确认，其他输入取消 > ")
	value, err := ui.line(ctx)
	if err == io.EOF {
		return false, nil
	}
	return value == "yes", err
}

func (ui *analysisConsole) Ask(ctx context.Context, question string, options []string) (string, error) {
	fmt.Fprintln(ui.err, analysisText(question))
	for i, choice := range options {
		fmt.Fprintf(ui.err, "%d. %s\n", i+1, analysisText(choice))
	}
	fmt.Fprint(ui.err, "> ")
	answer, err := ui.line(ctx)
	if i, e := strconv.Atoi(answer); e == nil && i >= 1 && i <= len(options) {
		return options[i-1], err
	}
	return answer, err
}

func (ui *analysisConsole) turn(ctx context.Context, s *runner.Session, text, skill string) error {
	before := len(s.Messages)
	err := s.Prompt(ctx, text, skill)
	for _, m := range s.Messages[before:] {
		switch m.Role {
		case "assistant":
			fmt.Fprintln(ui.out, analysisText(m.Text))
		case "tool":
			fmt.Fprintln(ui.err, analysisText(m.Text))
		}
	}
	return err
}

func (ui *analysisConsole) chat(ctx context.Context, s *runner.Session, catalog analysis.SkillCatalog, skill string) error {
	fmt.Fprintln(ui.err, "只读分析  /tools  /skills  /skill 来源:名称 [问题]  /exit")
	if skill != "" {
		fmt.Fprintln(ui.err, "首轮 Skill", analysisText(skill))
	}
	for {
		fmt.Fprint(ui.err, "analysis> ")
		line, err := ui.line(ctx)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		cmd, rest, _ := strings.Cut(line, " ")
		switch cmd {
		case "":
			continue
		case "/exit":
			return nil
		case "/tools":
			fmt.Fprintln(ui.out, strings.Join(s.Config.Tools, ", "))
		case "/skills":
			items, err := catalog.List(s.Config.Skills.Sources)
			if err != nil {
				fmt.Fprintln(ui.err, analysisText(err.Error()))
				continue
			}
			for _, item := range items {
				if slices.Contains(s.Config.Skills.Enabled, item.ID) {
					fmt.Fprintln(ui.out, analysisText(item.ID+"  "+item.Description))
				}
			}
		default:
			if cmd == "/skill" {
				id, question, _ := strings.Cut(strings.TrimSpace(rest), " ")
				if id == "" {
					fmt.Fprintln(ui.err, "/skill 来源:名称 [问题]")
					continue
				}
				line, skill = question, id
			} else if strings.HasPrefix(cmd, "/") {
				fmt.Fprintln(ui.err, "未知分析命令")
				continue
			}
			if err := ui.turn(ctx, s, line, skill); err != nil {
				fmt.Fprintln(ui.err, analysisText(err.Error()))
			}
			skill = ""
		}
	}
}
