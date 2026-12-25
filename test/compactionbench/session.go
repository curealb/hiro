// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type trial struct {
	*coding.Session
	full        *fullProfile
	metrics     *collector
	reportUsage bool
}

func (opts options) compactionStrategy() (codingagent.CompactionStrategy, error) {
	if opts.strategy == "full" {
		return codingagent.CompactionStrategyMultiTier, nil
	}
	strategy, ok := codingagent.ParseCompactionStrategy(opts.strategy)
	if !ok {
		return "", fmt.Errorf("unknown strategy %q (want full-summary, multi-tier or full)", opts.strategy)
	}
	return strategy, nil
}

func newSession(ctx context.Context, opts options, root string) (*trial, error) {
	strategy, err := opts.compactionStrategy()
	if err != nil {
		return nil, err
	}
	cwd := opts.cwd
	if cwd == "" {
		cwd = filepath.Join(root, "work")
		if err := os.Mkdir(cwd, 0o700); err != nil {
			return nil, err
		}
	} else if info, err := os.Stat(cwd); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("cwd %q is not a directory", cwd)
	}

	// The parent of AgentDir holds project memory. Only explicit sharing
	// places the ephemeral agent directory directly under a persistent root.
	agentDir := filepath.Join(root, "agent")
	if opts.projectRoot != "" {
		agentDir = root
	}
	coding.EnableTestFauxProvider()
	services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{
		CWD:                cwd,
		AgentDir:           agentDir,
		SettingsManager:    coding.NewInMemorySettingsManager(coding.Settings{}),
		ModelRuntimeSignal: ctx,
	})
	if err != nil {
		return nil, err
	}
	model, err := benchmarkModel(services, opts.model, opts.window)
	if err != nil {
		services.Close()
		return nil, err
	}
	if opts.endpoint != "" {
		if opts.model != "deepseek/deepseek-flash" && opts.model != "deepseek/deepseek-v4-pro" {
			services.Close()
			return nil, errors.New("unsupported benchmark gateway model")
		}
		custom := *model
		custom.ProviderMeta.BaseURL = opts.endpoint
		model = services.ModelRuntime().BindModelObject(&custom)
	}
	settings := coding.SessionOptions{
		Model:          model,
		NoSession:      true,
		ResourceLoader: coding.NoResources,
	}
	if opts.restore != nil {
		manager, err := coding.NewInMemorySessionManager(cwd)
		if err != nil {
			services.Close()
			return nil, err
		}
		for _, entry := range opts.restore {
			if err := manager.AppendEntry(entry); err != nil {
				services.Close()
				return nil, err
			}
		}
		settings.SessionManager = manager
	}
	var metrics *collector
	if opts.metricsPath != "" || opts.replay != "" {
		metrics = &collector{}
		settings.OnContextMaintenance = metrics.onMaintenance
	}
	if opts.snapshotDir != "" {
		settings.BeforeAutoCompaction = capture(opts.snapshotDir)
	}
	var full *fullProfile
	if opts.strategy == "full" {
		full, err = prepareFull(ctx, services, &settings, opts)
		if err != nil {
			services.Close()
			return nil, err
		}
	}
	s, err := coding.NewSession(services, settings)
	if err != nil {
		services.Close()
		return nil, err
	}
	s.SetCompactionStrategy(strategy)
	if full != nil {
		if err := full.bind(s, opts.childStream); err != nil {
			_ = s.Close()
			services.Close()
			return nil, err
		}
	}
	if got, want := s.Model().Capabilities.ContextWindow, model.Capabilities.ContextWindow; got != want {
		_ = s.Close()
		services.Close()
		return nil, fmt.Errorf("active context window is %d, want %d", got, want)
	}
	if metrics != nil {
		s.SubscribeFunc(metrics.onEvent)
	}
	return &trial{Session: s, full: full, metrics: metrics, reportUsage: opts.reportUsage}, nil
}

func benchmarkModel(services *coding.AgentSessionServices, spec string, window int) (*ai.Model, error) {
	model, err := coding.BuildModel(spec, services)
	if err != nil {
		return nil, err
	}
	if coding.IsVirtualModel(model) {
		return nil, errors.New("a fixed physical model is required")
	}
	native := model.Capabilities.ContextWindow
	if window == 0 {
		window = native
	}
	settings, err := services.SettingsManager().GetCompactionSettings(model)
	if err != nil {
		return nil, err
	}
	if window <= settings.ReserveTokens || window > native {
		return nil, fmt.Errorf("context window %d must exceed reserve %d and fit native window %d", window, settings.ReserveTokens, native)
	}
	if window != native {
		// A plain copy can be replaced by the registry's native limits at request time.
		reduced := *model
		reduced.Capabilities.ContextWindow = window
		model = services.ModelRuntime().BindModelObject(&reduced)
		if model.Capabilities.ContextWindow != window {
			return nil, fmt.Errorf("could not bind context window %d", window)
		}
	}
	return model, nil
}

func send(ctx context.Context, s *trial, prompt string) (string, error) {
	messages, err := s.Send(ctx, prompt)
	if err != nil {
		return "", err
	}
	// Send can report provider failures on the last assistant message alone.
	// Inspect this turn only, even when compaction has replaced its history.
	for _, msg := range slices.Backward(messages) {
		a := msg.Assistant
		if a == nil {
			continue
		}
		if a.StopReason != ai.StopReasonStop {
			return "", fmt.Errorf("assistant stopped (%s): %s", a.StopReason, a.ErrorMessage)
		}
		var text strings.Builder
		for _, block := range a.Content {
			if part, ok := block.(ai.TextContent); ok {
				text.WriteString(part.Text)
			}
		}
		return text.String(), nil
	}
	return "", errors.New("turn ended without an assistant message")
}

// Memory runs asynchronously between turns. Close cancels it, so drain once
// after the final prompt with a budget independent of the last turn's deadline.
func finishSession(s *trial, timeout time.Duration) error {
	var childErr error
	if s.full != nil {
		childErr = drainSubagents(s, timeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	err := s.WaitPostTurnMemoryJobs(ctx)
	if s.metrics != nil {
		s.metrics.recordWait(time.Since(start), err)
	}
	if err != nil {
		// Close signals cancellation without joining the worker. Give it a
		// bounded chance to leave before its services and files are released.
		closeErr := s.Close()
		grace, cancelGrace := context.WithTimeout(context.Background(), time.Second)
		defer cancelGrace()
		return errors.Join(childErr, fmt.Errorf("wait for memory jobs: %w", err), closeErr, s.WaitPostTurnMemoryJobs(grace))
	}
	return errors.Join(childErr, s.Close())
}
