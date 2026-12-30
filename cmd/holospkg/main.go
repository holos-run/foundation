// Command holospkg converts upstream Helm charts and manifests to the packages
// of the Holos foundation, checks them and publishes them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/holos-run/foundation/convert"
	"github.com/holos-run/foundation/publish"
)

const usage = `usage:
  holospkg convert -package DIR[,DIR...] [-version VERSION -sha256 DIGEST[,DIGEST...]] [-pull-request]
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
	packages := f.String("package", "", "directory of the package, such as packages/coredns, or several with commas between them")
	version := f.String("version", "", "upstream version of each package (default: the one in its package.yaml)")
	sha256 := f.String("sha256", "", "SHA-256 of the upstream file of each package, in the same order, needed for another version")
	pullRequest := f.Bool("pull-request", false, "open a pull request with the change, for the job on GitHub")
	f.Parse(args)
	if *packages == "" || f.NArg() > 0 {
		return errors.New(usage)
	}
	dirs, digests := strings.Split(*packages, ","), strings.Split(*sha256, ",")
	if *sha256 == "" {
		digests = make([]string, len(dirs))
	}
	if len(digests) != len(dirs) {
		return fmt.Errorf("got %d packages and %d digests: give one digest for each package", len(dirs), len(digests))
	}
	// Go on after an error, so that one run names every digest that is missing.
	var results []convert.Result
	var errs []error
	for i, dir := range dirs {
		r, err := convert.Run(ctx, convert.Options{Dir: dir, Version: *version, SHA256: digests[i]})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dir, err))
			continue
		}
		if len(results) > 0 && r.Upstream.Version != results[0].Upstream.Version && *pullRequest {
			errs = append(errs, fmt.Errorf("%s: it has the version %s and %s has %s: open a pull request for each version",
				dir, r.Upstream.Version, results[0].Name, results[0].Upstream.Version))
		}
		fmt.Println(r)
		results = append(results, r)
	}
	if err := errors.Join(errs...); err != nil || !*pullRequest {
		return err
	}
	url, err := convert.PullRequest(ctx, dirs, results)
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
		if dirs, err = filepath.Glob("packages/*"); err != nil {
			return err
		}
		if len(dirs) == 0 {
			return errors.New("there is no packages/ here")
		}
	}
	var errs []error
	for _, d := range dirs {
		if !convert.IsConverted(d) {
			if err := render(d); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", d, err))
				continue
			}
			fmt.Printf("%s: it passes, and a person wrote it\n", filepath.Base(d))
			continue
		}
		r, err := convert.Check(ctx, d, nil)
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

// render renders a package that a person wrote. Its dependencies can be packages of
// this repository that are not released yet.
func render(dir string) error {
	registry, err := publish.LocalRegistry(dir, os.Getenv("CUE_REGISTRY"))
	if err != nil {
		return err
	}
	return convert.Render(dir, registry)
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
