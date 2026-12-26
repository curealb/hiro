package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"

	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/webui"
)

type webOptions struct {
	port         int
	noOpen       bool
	requireToken bool
}

func parseWebArgs(args []string, out, errOut io.Writer) (*webOptions, []string, int) {
	var opts webOptions
	flags := flag.NewFlagSet("hiro web", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: hiro web [options]")
		flags.PrintDefaults()
	}
	flags.IntVar(&opts.port, "port", 3080, "loopback port (0 selects a free port)")
	flags.BoolVar(&opts.noOpen, "no-open", false, "print the URL without opening a browser")
	flags.BoolVar(&opts.requireToken, "require-token", false, "require a private link on shared machines (always enabled for port 0)")
	// Pass these through the existing argument parser and validation.
	headless := []string{"--mode", "rpc"}
	for _, name := range []string{"model", "provider", "tools", "exclude-tools", "extension", "e"} {
		key := "--" + name
		if name == "e" {
			key = "-e"
		}
		flags.Func(name, "same as hiro "+key, func(value string) error {
			headless = append(headless, key, value)
			return nil
		})
	}
	for _, name := range []string{"offline", "no-extensions", "no-mcp", "no-tools", "no-builtin-tools", "no-skills", "continue"} {
		flags.BoolFunc(name, "same as hiro --"+name, func(value string) error {
			enabled, err := strconv.ParseBool(value)
			if enabled {
				headless = append(headless, "--"+name)
			}
			return err
		})
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		flags.SetOutput(out)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, nil, 0
		}
		return nil, nil, 2
	}
	if flags.NArg() != 0 || opts.port < 0 || opts.port > 65535 {
		fmt.Fprintln(errOut, "hiro web: expected options only and a port from 0 to 65535")
		return nil, nil, 2
	}
	return &opts, headless, 0
}

func runWebMode(parent context.Context, opts webOptions, resources rpcModeResources) int {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(opts.port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "hiro web: %v\n", err)
		return 1
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	rt, closeFactory, err := resources.newRuntime(ctx, parent)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hiro web: %v\n", err)
		return 1
	}
	defer closeFactory()
	// Keep extension subprocesses alive through session_shutdown.
	done := make(chan struct{})
	defer close(done)
	setTerminationShutdownHook(func() { cancel(); <-done })
	defer setTerminationShutdownHook(nil)
	err = webui.Serve(ctx, listener, rt, opts.port, opts.requireToken, func(url string) {
		fmt.Fprintln(codingagent.RawStdoutWriter(), url)
		if !opts.noOpen && os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_CLIENT") == "" && os.Getenv("SSH_TTY") == "" {
			codingagent.OpenBrowser(url)
		}
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "hiro web: %v\n", err)
		return 1
	}
	return 0
}
