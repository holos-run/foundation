// Command holospkg converts upstream Helm charts and manifests to the packages
// of the Holos foundation, checks them and publishes them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"

	"github.com/holos-run/foundation/convert"
	"github.com/holos-run/foundation/publish"
)

const usage = `usage:
  holospkg convert -package DIR [-version VERSION -sha256 DIGEST] [-pull-request]
  holospkg check   -package DIR | -all
  holospkg publish -package DIR -version VERSION`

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
	case "publish":
		return runPublish(ctx, args[1:])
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
		var err error
		if dirs, err = converted(); err != nil {
			return err
		}
	}
	var errs []error
	for _, d := range dirs {
		r, err := convert.Check(ctx, d)
		if err == nil && r.Name != filepath.Base(d) {
			err = fmt.Errorf("package.yaml names the package %s", r.Name)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d, err))
			continue
		}
		fmt.Println(r)
	}
	return errors.Join(errs...)
}

// converted returns the packages that holospkg made: each directory in
// packages/ with a package.yaml, or with a generated file, so that a package
// without its package.yaml fails. The others are written by hand.
func converted() ([]string, error) {
	seen := map[string]bool{}
	for _, pattern := range []string{"packages/*/package.yaml", "packages/*/*.gen.cue"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			seen[filepath.Dir(f)] = true
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("there is no packages/*/package.yaml here")
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// runPublish prints only the digest to standard output, for the job that signs
// it.
func runPublish(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("publish", flag.ExitOnError)
	dir := f.String("package", "", "directory of the package, such as packages/coredns")
	version := f.String("version", "", "version of the package, such as v0.1.0, which is not the upstream version")
	f.Parse(args)
	if *dir == "" || *version == "" || f.NArg() > 0 {
		return errors.New(usage)
	}
	registry := os.Getenv("CUE_REGISTRY")
	if registry == "" {
		return errors.New("set CUE_REGISTRY to the registry, such as packages.holos.run=quay.io/holos-run")
	}
	r, err := publish.Run(ctx, publish.Options{Dir: *dir, Version: *version, Registry: registry})
	if err != nil {
		return fmt.Errorf("%s: %w", *dir, err)
	}
	fmt.Fprintf(os.Stderr, "%s is at %s\n", r.Module, r.Repository)
	fmt.Println(r.Digest)
	return nil
}
