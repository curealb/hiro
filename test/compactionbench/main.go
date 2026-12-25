// SPDX-License-Identifier: MIT

// Command compactionbench runs one coding session, exchanging one JSON line per turn.
package main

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
	"strings"
	"syscall"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

type options struct {
	projectRoot, proxyDomains, toolApprovals, planApprovals string
	childStream                                             agent.StreamFn
	model, strategy, cwd                                    string
	restore                                                 []json.RawMessage
	metricsPath                                             string
	gateway, endpoint, snapshotDir, replay                  string
	reportUsage                                             bool
	window                                                  int
	timeout, memoryWait                                     time.Duration
}

func main() {
	var opts options
	flag.StringVar(&opts.model, "model", "deepseek/deepseek-flash", "provider/model")
	flag.StringVar(&opts.strategy, "strategy", "full-summary", "full-summary, multi-tier or full")
	flag.StringVar(&opts.projectRoot, "project-memory-root", "", "full: private existing directory for project memory shared across sessions (requires -cwd)")
	flag.StringVar(&opts.proxyDomains, "proxy-domains", "", "full: enable network with HTTP proxy for comma-separated domains (default: offline)")
	flag.StringVar(&opts.toolApprovals, "tool-approvals", "", "full: comma-separated allow_once, allow_session, deny or cancel (default: always allow_once)")
	flag.StringVar(&opts.planApprovals, "plan-approvals", "", "full: comma-separated approve or reject (default: approve nonempty plans)")
	flag.IntVar(&opts.window, "window", 0, "context window in tokens (0 uses the native window)")
	flag.StringVar(&opts.cwd, "cwd", "", "existing task directory to edit in place (default: temporary workspace)")
	flag.DurationVar(&opts.timeout, "timeout", 30*time.Minute, "time limit per turn")
	flag.DurationVar(&opts.memoryWait, "memory-timeout", time.Minute, "time limit per drain at exit (subagents, then memory)")
	flag.StringVar(&opts.metricsPath, "metrics", "", "write task metrics to a new JSON file")
	flag.BoolVar(&opts.reportUsage, "report-usage", false, "include cumulative recorded usage in each reply")
	flag.StringVar(&opts.gateway, "gateway-socket", "", "route DeepSeek through a local Unix socket")
	flag.StringVar(&opts.snapshotDir, "snapshot-dir", "", "new private directory for pre-compaction snapshots")
	flag.StringVar(&opts.replay, "replay", "", "compare auto-compaction on a single frozen snapshot")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "compactionbench: send JSON lines on stdin, one {\"prompt\":\"...\"} per turn")
		os.Exit(2)
	}
	// Requests can wait behind another trial's stream before receiving
	// headers. The turn and memory contexts still enforce their deadlines.
	if opts.gateway != "" {
		if err := ai.ConfigureHTTPDispatcher(0); err != nil {
			fmt.Fprintln(os.Stderr, "compactionbench:", err)
			os.Exit(1)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Closing inherited stdin need not interrupt a blocking read. A Go pipe
	// lets a signal stop an idle runner and still drain memory and clean up.
	in, writer := io.Pipe()
	go func() {
		_, err := io.Copy(writer, os.Stdin)
		_ = writer.CloseWithError(err)
	}()
	context.AfterFunc(ctx, func() { _ = in.Close() })
	err := run(ctx, opts, in, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "compactionbench:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, opts options, in io.Reader, out io.Writer) (err error) {
	if opts.timeout <= 0 || opts.memoryWait <= 0 {
		return errors.New("timeout and memory-timeout must be positive")
	}
	if opts.strategy != "full" && (opts.projectRoot != "" || opts.proxyDomains != "" || opts.toolApprovals != "" || opts.planApprovals != "") {
		return errors.New("project memory, proxy and approval options require -strategy full")
	}
	if opts.projectRoot != "" && opts.cwd == "" {
		return errors.New("-project-memory-root requires -cwd")
	}
	if opts.replay != "" {
		// Replay overrides the strategy for each variant. Validate the original flag first.
		if _, err := opts.compactionStrategy(); err != nil {
			return err
		}
		if opts.strategy == "full" {
			return errors.New("replay compares compaction strategies only")
		}
	}
	root, err := os.MkdirTemp(opts.projectRoot, "compactionbench-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()

	if opts.gateway != "" {
		server, err := startGateway(opts.gateway)
		if err != nil {
			return err
		}
		defer server.Close()
		opts.endpoint = "http://" + server.Addr
	}
	if opts.replay != "" {
		return replay(ctx, opts, root, out)
	}
	if opts.snapshotDir != "" {
		if err := os.Mkdir(opts.snapshotDir, 0o700); err != nil {
			return err
		}
	}
	s, err := newSession(ctx, opts, root)
	if err != nil {
		return err
	}
	defer s.Services().Close()
	if opts.metricsPath != "" {
		file, openErr := os.OpenFile(opts.metricsPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr != nil {
			return errors.Join(fmt.Errorf("create metrics: %w", openErr), s.Close())
		}
		// Run after the memory drain, including on failed turns and timeouts.
		defer func() {
			report := s.metrics.report(s, err)
			err = errors.Join(err, json.NewEncoder(file).Encode(report), file.Close())
		}()
	}
	defer func() { err = errors.Join(err, finishSession(s, opts.memoryWait)) }()
	return runTurns(ctx, s, opts.timeout, in, out)
}

type sessionInfo struct {
	SessionID     string `json:"session_id"`
	Strategy      string `json:"strategy"`
	Model         string `json:"model"`
	ContextWindow int    `json:"context_window"`
	ThinkingLevel string `json:"thinking_level"`
}

func (s *trial) info() sessionInfo {
	model := s.Model()
	strategy := string(s.CompactionStrategy())
	if s.full != nil {
		strategy = "full"
	}
	return sessionInfo{
		SessionID: s.ID(), Strategy: strategy,
		Model: model.ProviderID() + "/" + model.ID, ContextWindow: model.Capabilities.ContextWindow,
		ThinkingLevel: string(s.ThinkingLevel()),
	}
}

type reply struct {
	Turn int `json:"turn"`
	sessionInfo
	Text  string `json:"text"`
	Usage *usage `json:"usage,omitempty"`
}

func runTurns(ctx context.Context, s *trial, timeout time.Duration, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 8<<20)
	encoder := json.NewEncoder(out)
	turn := 0
	for scanner.Scan() {
		turn++
		var request struct {
			Prompt string `json:"prompt"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return fmt.Errorf("turn %d: invalid JSON: %w", turn, err)
		}
		if strings.TrimSpace(request.Prompt) == "" {
			return fmt.Errorf("turn %d: prompt is required", turn)
		}
		turnCtx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		if s.metrics != nil {
			s.metrics.startTurn(turn)
		}
		text, err := send(turnCtx, s, request.Prompt)
		cancel()
		if s.metrics != nil {
			s.metrics.endTurn(time.Since(start), err)
		}
		if err != nil {
			return fmt.Errorf("turn %d: %w", turn, err)
		}
		response := reply{Turn: turn, sessionInfo: s.info(), Text: text}
		if s.reportUsage {
			total := totalUsage(s.SessionManager().Accounting().Tokens)
			response.Usage = &total
		}
		if err := encoder.Encode(response); err != nil {
			return fmt.Errorf("turn %d: write reply: %w", turn, err)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read turn %d: %w", turn+1, err)
	}
	if turn == 0 {
		return errors.New("expected at least one JSON prompt on stdin")
	}
	return nil
}
