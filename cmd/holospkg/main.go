// Command holospkg converts upstream Helm charts and manifests to the packages
// of the Holos foundation, and checks them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/holos-run/foundation/convert"
)

const usage = `usage:
  holospkg convert -package DIR [-version VERSION -sha256 DIGEST] [-pull-request]
  holospkg check   -package DIR | -all`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "holospkg:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "convert":
		return runConvert(ctx, args[1:])
	case "check":
		return runCheck(ctx, args[1:])
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

func runConvert(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("convert", flag.ExitOnError)
	dir := f.String("package", "", "directory of the package, such as packages/coredns")
	version := f.String("version", "", "upstream version (default: the one in package.yaml)")
	sha256 := f.String("sha256", "", "SHA-256 of the upstream file, needed for another version")
	pullRequest := f.Bool("pull-request", false, "open a pull request with the change, for the job on GitHub")
	f.Parse(args)
	if *dir == "" || f.NArg() > 0 {
		return errors.New(usage)
	}
	r, err := convert.Run(ctx, convert.Options{Dir: *dir, Version: *version, SHA256: *sha256})
	if err != nil {
		return fmt.Errorf("%s: %w", *dir, err)
	}
	fmt.Println(r)
	if !*pullRequest {
		return nil
	}
	url, err := convert.PullRequest(ctx, *dir, r)
	if err != nil {
		return err
	}
	fmt.Println(url)
	return nil
}

func runCheck(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("check", flag.ExitOnError)
	dir := f.String("package", "", "directory of the package, such as packages/coredns")
	all := f.Bool("all", false, "check every package in packages/")
	f.Parse(args)
	if (*dir == "") != *all || f.NArg() > 0 {
		return errors.New(usage)
	}
	dirs := []string{*dir}
	if *all {
		specs, err := filepath.Glob("packages/*/package.yaml")
		if err != nil {
			return err
		}
		if len(specs) == 0 {
			return errors.New("there is no packages/*/package.yaml here")
		}
		dirs = dirs[:0]
		for _, s := range specs {
			dirs = append(dirs, filepath.Dir(s))
		}
	}
	var errs []error
	for _, d := range dirs {
		r, err := convert.Check(ctx, d)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d, err))
			continue
		}
		fmt.Println(r)
	}
	return errors.Join(errs...)
}
