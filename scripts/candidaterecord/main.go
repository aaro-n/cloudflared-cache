// Command candidaterecord manages candidate-record-v2 identity and
// verification result creation/validation. Legacy candidate-record-v1
// parsing and validation remain available only for historical read-only
// compatibility and are not exposed as new-flow commands.
// The candidate workflow builds the stdlib-only core subset (create/verify).
// Promote/Recover helpers are compiled from the scripts/candidaterecord module.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return nil
}

var nowFunc = func() time.Time { return time.Now().UTC() }

// nowUTC returns the current time truncated to whole seconds so stored RFC3339
// event timestamps and validation comparisons agree exactly.
func nowUTC() time.Time {
	return nowFunc().UTC().Truncate(time.Second)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if err := runCLI(args, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "candidaterecord:", err)
		return 1
	}
	return 0
}

type cliCommandFunc func(args []string, stdout, stderr io.Writer) error

var cliCommands = map[string]cliCommandFunc{}

func registerCLICommand(name string, fn cliCommandFunc) {
	if _, exists := cliCommands[name]; exists {
		panic("candidaterecord: duplicate CLI command " + name)
	}
	cliCommands[name] = fn
}

func runCLI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: candidaterecord <command> [flags]")
		return errors.New("missing command")
	}
	switch args[0] {
	case "create":
		return cmdCreate(args[1:], stderr)
	case "verify":
		return cmdVerify(args[1:], stdout, stderr)
	}
	if cmd, ok := cliCommands[args[0]]; ok {
		return cmd(args[1:], stdout, stderr)
	}
	return fmt.Errorf("unknown command %q", args[0])
}
