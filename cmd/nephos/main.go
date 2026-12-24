// Command nephos is the Nephos CLI. It runs on the learner's machine and talks
// to nephosd inside the appliance over the REST API.
//
// M1 includes appliance lifecycle, VPC/subnet/instance commands and console.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Amrzxk/nephos/internal/version"
)

// Exit codes are part of the CLI contract (ARCHITECTURE §6): 0 success,
// 1 error, 2 usage error, 3 a check did not match its expectation.
const (
	exitOK    = 0
	exitUsage = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runWithConfig(ctx, os.Args[1:], os.Stdout, os.Stderr, resourceConfig{})
	stop()
	os.Exit(code)
}

func run(args []string, stdout, stderr *os.File) int {
	return runWithConfig(context.Background(), args, stdout, stderr, resourceConfig{})
}

func runWithConfig(ctx context.Context, args []string, stdout, stderr *os.File, cfg resourceConfig) int {
	fs := flag.NewFlagSet("nephos", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the version as JSON")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "nephos %s\n\nUsage:\n  nephos version [--json]\n  nephos up [--memory=4g] [--cpus=2] [--pids-limit=4096]\n  nephos down [--purge [--yes]]\n  nephos status\n  nephos vpc create|list|describe|modify|delete ...\n  nephos subnet create|list|describe|delete ...\n  nephos instance run|list|describe|stop|start|reboot|terminate|console-output ...\n  nephos ami list|describe ...\n  nephos key-pair create|import|list|describe|delete ...\n  nephos console <name-or-id> [-- command ...]\n  nephos reset [--timeout=5m]\n  nephos reset --hard [--yes] [--memory=...] [--cpus=...] [--pids-limit=...]\n", version.Get().Version)
	}

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	switch cmd := fs.Arg(0); cmd {
	case "", "version":
		if fs.NArg() > 1 {
			versionFlags := flag.NewFlagSet("version", flag.ContinueOnError)
			versionFlags.SetOutput(stderr)
			jsonAfter := versionFlags.Bool("json", false, "print the version as JSON")
			if err := versionFlags.Parse(fs.Args()[1:]); err != nil {
				return exitUsage
			}
			if versionFlags.NArg() != 0 {
				fmt.Fprintln(stderr, "nephos version: unexpected arguments")
				return exitUsage
			}
			*asJSON = *asJSON || *jsonAfter
		}
		return printVersion(stdout, stderr, *asJSON)
	case "up":
		return runUp(ctx, fs.Args()[1:], stdout, stderr)
	case "down":
		return runDown(ctx, fs.Args()[1:], os.Stdin, stdout, stderr)
	case "status":
		return runStatus(ctx, fs.Args()[1:], stdout, stderr)
	case "vpc", "subnet":
		return runResource(ctx, cmd, fs.Args()[1:], stdout, stderr, cfg)
	case "instance":
		return runInstance(ctx, fs.Args()[1:], stdout, stderr, cfg)
	case "ami":
		return runAMI(ctx, fs.Args()[1:], stdout, stderr, cfg)
	case "key-pair":
		return runKeyPair(ctx, fs.Args()[1:], stdout, stderr, cfg)
	case "console":
		return runConsole(ctx, fs.Args()[1:], os.Stdin, stdout, stderr, cfg, nil)
	case "reset":
		return runReset(ctx, fs.Args()[1:], os.Stdin, stdout, stderr, cfg)
	default:
		fmt.Fprintf(stderr, "nephos: unknown command %q\n", cmd)
		fs.Usage()
		return exitUsage
	}
}

func printVersion(stdout, stderr *os.File, asJSON bool) int {
	info := version.Get()
	if !asJSON {
		fmt.Fprintln(stdout, info)
		return exitOK
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(info); err != nil {
		fmt.Fprintf(stderr, "nephos: encoding version: %v\n", err)
		return 1
	}
	return exitOK
}
