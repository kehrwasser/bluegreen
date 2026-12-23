// Package cli handles command-line arguments and presentation.
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/kehrwasser/bluegreen/internal/compose"
)

type pairLoader func(context.Context, string, string) (compose.Pair, error)

func Run(ctx context.Context, args []string, out, errOut io.Writer) error {
	return run(ctx, args, out, errOut, compose.LoadPair)
}

func run(ctx context.Context, args []string, out, errOut io.Writer, load pairLoader) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(out, "Usage: bluegreen plan --old <compose.yml> --new <compose.yml>")
		return nil
	}
	if args[0] != "plan" {
		return fmt.Errorf("unknown command %q (use --help)", args[0])
	}
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	flags.SetOutput(errOut)
	oldPath := flags.String("old", "", "Path to the old Compose file")
	newPath := flags.String("new", "", "Path to the new Compose file")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *oldPath == "" || *newPath == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: bluegreen plan --old <compose.yml> --new <compose.yml>")
	}
	pair, err := load(ctx, *oldPath, *newPath)
	if err != nil {
		return err
	}

	// Do not print normalized Compose values, which may contain secrets.
	fmt.Fprintf(out, "Old services (%d): %v\n", len(pair.Old.Services), pair.Old.ServiceNames())
	fmt.Fprintf(out, "New services (%d): %v\n", len(pair.New.Services), pair.New.ServiceNames())
	fmt.Fprintln(out, "Both Compose files loaded and validated. Deployment planning is not implemented yet.")
	return nil
}
