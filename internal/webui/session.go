// Package webui serves one hiro runtime to local browser tabs.
package webui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

// app owns the active session. Only one operation may change the runtime at
// once. Never hold mu while invoking the agent or awaiting a browser decision.
type app struct {
	ctx          context.Context
	cancel       context.CancelFunc
	rt           *coding.Runtime
	agentDir     string
	logoutKey    []byte
	stableLink   bool
	directAccess bool
	sessionDir   string
	wg           sync.WaitGroup
	queue        taskQueue

	inputMu       sync.Mutex // serialize queue input hooks with the run's final queue check
	mu            sync.Mutex
	runCtx        context.Context
	pausedDrafts  map[draftOwner][]queuedInput
	controls      map[sessionOwner]sessionControls
	session       *coding.Session
	analysis      *runner.Session
	analysisState *runner.State
	codingConfig  analysis.CodingConfig
	models        []model
	plugins       catalog
	abort         context.CancelFunc
	stopping      bool
	pending       []*dialog
	loginPrompt   *dialog
	feed
}

// Unsent drafts live in memory and must not follow a replaced log file.
type draftOwner struct{ path, sessionID string }

type model struct {
	Images   bool   `json:"images,omitempty"`
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Name     string `json:"name"`
}

func modelInfo(m *ai.Model) model {
	if m == nil {
		return model{}
	}
	return model{Images: slices.Contains(m.Input, ai.ModelInputImage), Provider: m.ProviderMeta.ProviderID, ID: m.ID, Name: m.DisplayName}
}

func newApp(ctx context.Context, rt *coding.Runtime) *app {
	ctx, cancel := context.WithCancel(ctx)
	session := rt.Session()
	a := &app{
		ctx: ctx, cancel: cancel, rt: rt, session: session,
		agentDir: rt.Services().AgentDir(), sessionDir: session.Inner().GetCustomSessionDir(), logoutKey: []byte(rand.Text()),
	}
	a.changed = make(chan struct{})
	a.CWD = session.CWD()
	a.Workspaces = a.loadWorkspaces()
	rt.SetBeforeSessionInvalidate(a.rememberControls)
	rt.SetRebindSession(a.bind)
	rt.SetReload(a.reload)
	return a
}

func (a *app) bind(ctx context.Context, s *coding.Session) error {
	s.EnableCodingEditGuard()
	ui := &browserUI{UIContext: extension.NoopUIContext, app: a, session: s}
	a.mu.Lock()
	saved := a.controls[sessionOwner{s.CWD(), s.Path(), s.ID()}]
	a.mu.Unlock()
	if saved.permission == "" {
		saved.permission = "ask"
	}
	var warning string
	if err := s.SetBoundPermissions(ctx, permissionModes[saved.permission], saved.permission == "workspace", ui); err != nil {
		warning = "无法恢复工作区权限，已切换为逐次审批。" + err.Error()
		saved.permission = "ask"
		if err := s.SetBoundPermissions(ctx, permissions.ModeDefault, false, ui); err != nil {
			return err
		}
	}
	cfg, cfgErr := s.SettingsManager().GetCodingToolsConfig()
	if cfgErr == nil {
		cfgErr = a.bindCodingTools(s, cfg)
	}
	if cfgErr != nil {
		// A removed provider or invalid settings must leave the UI usable.
		// Do not send delegated work to a different model as a fallback.
		cfg = analysis.DefaultCodingConfig()
		cfg.Tools = []string{}
		cfg.Skills.Enabled = []string{}
		if err := a.bindCodingTools(s, cfg); err != nil {
			return err
		}
	}
	active := s.CodingToolsConfig()
	if saved.plan {
		if err := s.SetCodingPlan(true); err != nil {
			// A changed tool configuration must never silently restore full access.
			warning = "无法恢复计划模式，已切换为只读。" + err.Error()
			saved.permission = "readonly"
			if err := s.SetBoundPermissions(ctx, permissions.ModePlan, false, ui); err != nil {
				return err
			}
		}
	}
	actions := a.rt.ExtensionCommandActions(s)
	if host := s.ExtensionHost(); host != nil {
		if bridge := host.UIBridge(); bridge != nil {
			bridge.SetUIContext(ui)
			bridge.BindCommandActions(actions)
			bridge.SetUIPromptScope(s.ExtensionRunner())
		}
	}
	// The startup catalog request can finish after the browser's first frame.
	s.ModelRuntime().SetChangeListener(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.session == s {
			a.refreshSessionInfo(s)
			a.signal()
		}
	})
	history := transcript(s.Messages())
	a.mu.Lock()
	a.cancelDialogs()
	a.endAnalysis()
	if len(a.queued) > 0 && a.session.Path() != "" {
		if a.pausedDrafts == nil {
			a.pausedDrafts = make(map[draftOwner][]queuedInput)
		}
		owner := draftOwner{a.session.Path(), a.SessionID}
		for _, q := range a.queued {
			if q.Paused {
				a.pausedDrafts[owner] = append(a.pausedDrafts[owner], q)
			}
		}
	}
	a.session = s
	a.codingConfig = active
	if cfgErr != nil {
		a.Notice, a.NoticeKind = "编程工具配置无效，已停用额外工具。请在设置中重新保存。"+cfgErr.Error(), "warning"
	}
	if warning != "" {
		a.Notice, a.NoticeKind = warning, "warning"
	}
	a.Mode, a.Permission, a.PendingPermission = "standard", saved.permission, ""
	if s.CodingPlanActive() {
		a.Mode = "plan"
	}
	a.reset(history)
	a.runCtx = nil
	owner := draftOwner{s.Path(), s.ID()}
	a.queued = a.pausedDrafts[owner]
	delete(a.pausedDrafts, owner)
	a.SessionID, a.CWD, a.Name = s.ID(), s.CWD(), s.SessionName()
	if !hasWorkspace(a.Workspaces, a.CWD) {
		a.Workspaces = append(slices.Clone(a.Workspaces), workspace{Path: a.CWD})
	}
	a.refreshSessionInfo(s)
	a.signal()
	a.mu.Unlock()
	s.Subscribe(func(ev agent.AgentEvent) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.session == s {
			a.observe(ev)
		}
	})
	return s.BindExtensions(ctx, coding.ExtensionBindings{
		UIContext: ui, Mode: extension.ModeRPC, CommandContextActions: actions,
		ShutdownHandler: a.cancel,
		OnError:         func(e *extension.ExtensionError) { ui.Notify(e.Error, "error") },
	})
}

func (a *app) refreshSessionInfo(s *coding.Session) {
	a.Model = modelInfo(s.Model())
	a.Settings = describeSettings(s)
	models := []model{}
	for _, m := range s.AvailableModelSnapshot() {
		models = append(models, modelInfo(m))
	}
	if !slices.Equal(a.models, models) {
		a.ModelRevision++
	}
	a.models = models
}

var errBusy = errors.New("session is busy or has changed")

// A POST only admits an operation. Its lifetime belongs to the server, so
// refreshing a tab cannot abort a turn or implicitly answer an approval.
func (a *app) start(id, op string, f func(context.Context, *coding.Session) error) error {
	return a.startOperation(id, op, f, nil)
}

func (a *app) startOperation(id, op string, f func(context.Context, *coding.Session) error, done chan<- error) error {
	return a.startOnTranscript(id, "", op, f, done)
}

func (a *app) startRequest(r *http.Request, op string, f func(context.Context, *coding.Session) error) error {
	return a.startOnTranscript(r.Header.Get("X-Hiro-Session"), r.Header.Get("X-Hiro-Transcript"), op, f, nil)
}

func (a *app) startOnTranscript(id, transcriptID, op string, f func(context.Context, *coding.Session) error, done chan<- error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session
	// Check the browser's snapshot in the same critical section as admission.
	// Existing API clients without a transcript header keep session-only checks.
	if id != "" && id != a.SessionID || transcriptID != "" && transcriptID != a.TranscriptID {
		return errBusy
	}
	if a.ctx.Err() != nil || a.Busy != "" || a.stopping || len(a.pending) != 0 || !s.IsIdle() {
		return errBusy
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.Busy = op
	if op == "prompt" || op == "compact" {
		a.RunID, a.runCtx = rand.Text(), ctx
	}
	if op != "analysis" {
		a.Error, a.Notice, a.Command, a.NoticeKind = "", "", "", ""
	}
	if op == "branchSummary" || op == "analysis" || op == "bash" {
		a.RunID = rand.Text()
	}
	if op == "prompt" || op == "analysis" || op == "branchSummary" || op == "bash" {
		a.abort = cancel
	}
	a.signal()
	a.wg.Go(func() {
		defer cancel()
		err := f(ctx, s)
		if op == "prompt" || op == "compact" {
			err = a.finishQueued(ctx, s, cancel, err)
		}
		// Analysis and coding tool configuration reply synchronously. Their
		// handlers publish snapshots before waking the HTTP request.
		if done != nil {
			a.mu.Lock()
			a.Busy, a.abort, a.RunID = "", nil, ""
			a.signal()
			a.mu.Unlock()
			done <- err
			return
		}
		// A replacement may have installed a different Session. Collect its
		// immutable catalog after extension callbacks, outside the feed lock.
		plugins := describePlugins(a.rt.Session())
		a.mu.Lock()
		a.plugins = plugins
		a.PluginRevision++
		defer a.mu.Unlock()
		a.Busy, a.abort, a.RunID = "", nil, ""
		if err != nil && !errors.Is(err, context.Canceled) {
			a.Error = err.Error()
		}
		a.Name = a.session.SessionName()
		a.refreshSessionInfo(a.session)
		a.signal()
	})
	return nil
}

func (a *app) stop(id, runID string) error {
	a.mu.Lock()
	stale := id != "" && a.SessionID != id || runID != "" && a.RunID != runID
	if a.abort == nil || stale || (a.Busy == "branchSummary" || a.Busy == "bash") && runID == "" {
		a.mu.Unlock()
		return errBusy
	}
	s := a.session
	// Aborting a tool batch can itself advance the Agent to a final steering
	// poll. Withdraw pending drafts first, while admission is locked.
	a.pauseQueue(false)
	a.abort()
	a.abort = nil
	if a.Busy == "analysis" || a.Busy == "branchSummary" || a.Busy == "bash" {
		a.cancelDialogs()
		a.mu.Unlock()
		return nil
	}
	// Cancellation can finish the prompt before RequestAbort returns. Do
	// not let that request reach a subsequent turn on the same Session.
	a.stopping = true
	a.cancelDialogs()
	a.mu.Unlock()
	s.RequestAbort()
	a.mu.Lock()
	a.stopping = false
	a.mu.Unlock()
	return nil
}

func (a *app) close() error {
	a.cancel()
	a.mu.Lock()
	a.cancelDialogs()
	s := a.session
	a.mu.Unlock()
	s.RequestAbort()
	a.wg.Wait()
	a.mu.Lock()
	a.endAnalysis()
	a.mu.Unlock()
	if a.queue.lock != nil {
		return errors.Join(a.queue.lock.Unlock(), a.rt.Close())
	}
	return a.rt.Close()
}

type summary struct {
	CWD      string `json:"cwd"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Modified int64  `json:"modified"`
}

func (a *app) sessionStore(cwd string) *codingagent.SessionManager {
	return codingagent.NewSessionManagerWithAgentDir(cwd, a.sessionDir, a.agentDir)
}

func (a *app) list(ctx context.Context, cwd string, ungrouped bool) ([]summary, error) {
	a.mu.Lock()
	workspaces := a.Workspaces
	if cwd == "" {
		cwd = a.CWD
	}
	a.mu.Unlock()
	if !hasWorkspace(workspaces, cwd) {
		return nil, errors.New("unknown workspace")
	}
	store := a.sessionStore(cwd)
	load := store.ListCurrentSessions
	if ungrouped {
		load = store.ListAllSessions
	}
	infos, err := load(codingagent.SessionListOptions{Context: ctx})
	if err != nil {
		return nil, err
	}
	archives, err := a.readArchives()
	if err != nil {
		return nil, err
	}
	list := make([]summary, 0, len(infos))
	for _, info := range infos {
		if archives[info.Path] == info.ID || ungrouped && hasWorkspace(workspaces, info.CWD) {
			continue
		}
		name := info.Name
		if name == "" {
			name, _ = splitAttachments(strings.TrimSpace(info.FirstMessage))
		}
		name = fmt.Sprintf("%.100s", name)
		list = append(list, summary{info.CWD, info.ID, name, info.Modified.UnixMilli()})
	}
	return list, nil
}

func (a *app) switchTo(ctx context.Context, cwd, id string) error {
	var result extension.CancelledResult
	var err error
	if id == "" {
		result, err = a.rt.NewSessionAt(ctx, cwd)
	} else {
		// Never interpret browser input as a path. Resolve IDs only inside
		// the selected project's persisted session list.
		infos, listErr := a.sessionStore(cwd).ListCurrentSessions(codingagent.SessionListOptions{Context: ctx})
		if listErr != nil {
			return listErr
		}
		index := slices.IndexFunc(infos, func(info coding.SessionInfo) bool { return info.ID == id })
		if index < 0 {
			return errors.New("session not found")
		}
		result, err = a.rt.SwitchSession(ctx, infos[index].Path, &coding.SwitchSessionOptions{CwdOverride: cwd})
	}
	if result.Cancelled {
		return errors.New("session change cancelled")
	}
	return err
}

func setModel(s *coding.Session, selected model) error {
	for _, candidate := range s.AvailableModelSnapshot() {
		if candidate.ProviderMeta.ProviderID == selected.Provider && candidate.ID == selected.ID {
			return s.SetModel(candidate)
		}
	}
	return fmt.Errorf("model not available: %s/%s", selected.Provider, selected.ID)
}
