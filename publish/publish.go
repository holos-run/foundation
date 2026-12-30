// Package publish puts a package in a registry.
//
// Its functions take plain data, as those of the package convert do. Signing is
// not here: it is release/cosign.sh, which runs without this code.
package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"cuelabs.dev/go/oci/ociregistry"
	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modregistry"
	"cuelang.org/go/mod/module"
	"cuelang.org/go/mod/modzip"

	"github.com/holos-run/foundation/convert"
)

// Options says what to publish.
type Options struct {
	// Dir is the directory of the package, which has the name of the package.
	Dir string
	// Version is the version of the package, such as v0.1.0. It is not the
	// upstream version.
	Version string
	// Registry says where the module goes, in the form of $CUE_REGISTRY.
	Registry string
}

// Result says what is in the registry.
type Result struct {
	Module     module.Version
	Repository string // such as quay.io/holos-run/packages.holos.run/coredns
	Digest     string // of the manifest, such as sha256:...
}

// retryDelays are the waits before each new try when the registry refuses the
// push. Quay.io can refuse the first push to a new repository for a minute.
var retryDelays = []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second}

// Run checks and renders the package, and publishes it. A version that is there
// already with the same content is a success, so that a failed release can run
// again. Run never replaces a version.
func Run(ctx context.Context, o Options) (Result, error) {
	if o.Registry == "" {
		return Result{}, errors.New("no registry given")
	}
	mv, err := moduleVersion(o.Dir, o.Version)
	if err != nil {
		return Result{}, err
	}
	if err := check(ctx, o.Dir, o.Registry); err != nil {
		return Result{}, err
	}
	img, err := build(ctx, o.Dir, mv)
	if err != nil {
		return Result{}, err
	}
	for _, delay := range retryDelays {
		r, err := push(ctx, img, mv, o.Registry)
		if statusCode(err) != http.StatusForbidden {
			return r, err
		}
		fmt.Fprintf(os.Stderr, "%v: try again in %s\n", err, delay)
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(delay):
		}
	}
	return push(ctx, img, mv, o.Registry)
}

// moduleVersion returns the module path of the package with the version.
func moduleVersion(dir, version string) (module.Version, error) {
	f, err := readModuleFile(dir)
	if err != nil {
		return module.Version{}, err
	}
	mv, err := module.NewVersion(f.QualifiedModule(), version)
	if err != nil {
		return module.Version{}, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return module.Version{}, err
	}
	if path.Base(mv.BasePath()) != filepath.Base(dir) {
		return module.Version{}, fmt.Errorf("the directory %s has the module %s", dir, mv.BasePath())
	}
	return mv, nil
}

// check refuses a package that is not fit for a release. A registry takes a
// module that does not even compile.
func check(ctx context.Context, dir, registry string) error {
	// The dependencies are those that a site gets, such as the packages of a meta-package.
	reg, err := modconfig.NewRegistry(&modconfig.Config{CUERegistry: registry, ClientType: "holospkg"})
	if err != nil {
		return err
	}
	if convert.IsConverted(dir) {
		if _, err := convert.Check(ctx, dir, reg); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "LICENSE")); err != nil {
		return fmt.Errorf("a package needs its license: %w", err)
	}
	files, err := modzip.CheckDir(dir)
	if err != nil {
		return err
	}
	// The module would lack these files without a word, such as a LICENSE that is
	// a symbolic link.
	if len(files.Omitted) > 0 {
		return fmt.Errorf("the module would lack some files: %w", modzip.FileErrorList(files.Omitted))
	}
	if err := convert.Render(dir, reg); err != nil {
		return fmt.Errorf("render %s: %w", dir, err)
	}
	return nil
}

// image is a module as a registry has it.
type image struct {
	manifest ociregistry.Descriptor
	blobs    []ociregistry.Descriptor
	content  map[ociregistry.Digest][]byte // of the manifest and the blobs
}

// build makes the module in a registry in memory and reads it back. The same
// files and the same Go version give the same digest.
func build(ctx context.Context, dir string, mv module.Version) (image, error) {
	var zip bytes.Buffer
	if err := modzip.CreateFromDir(&zip, mv, dir); err != nil {
		return image{}, err
	}
	mem := ocimem.New()
	if err := modregistry.NewClient(mem).PutModule(ctx, mv, bytes.NewReader(zip.Bytes()), int64(zip.Len())); err != nil {
		return image{}, err
	}

	img := image{content: map[ociregistry.Digest][]byte{}}
	read := func(r ociregistry.BlobReader, err error) (ociregistry.Descriptor, error) {
		if err != nil {
			return ociregistry.Descriptor{}, err
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		img.content[r.Descriptor().Digest] = b
		return r.Descriptor(), err
	}
	var err error
	if img.manifest, err = read(mem.GetTag(ctx, mv.BasePath(), mv.Version())); err != nil {
		return image{}, err
	}
	var m ociregistry.Manifest
	if err := json.Unmarshal(img.content[img.manifest.Digest], &m); err != nil {
		return image{}, err
	}
	img.blobs = append(m.Layers, m.Config)
	for _, desc := range img.blobs {
		if _, err := read(mem.GetBlob(ctx, mv.BasePath(), desc.Digest)); err != nil {
			return image{}, err
		}
	}
	return img, nil
}

// push puts the image in the registry with the tag, unless the tag is there.
func push(ctx context.Context, img image, mv module.Version, registry string) (Result, error) {
	// Make a new client for each try, since a client keeps the token that the
	// registry gave it.
	resolver, err := modconfig.NewResolver(&modconfig.Config{CUERegistry: registry, ClientType: "holospkg"})
	if err != nil {
		return Result{}, err
	}
	loc, err := resolver.ResolveToRegistry(mv.BasePath(), mv.Version())
	if err != nil {
		return Result{}, err
	}
	r := Result{Module: mv, Repository: loc.Host + "/" + loc.Repository, Digest: string(img.manifest.Digest)}

	// Push the blobs before asking for the tag. Quay.io answers "unauthorized"
	// for a repository that does not exist, so that only a client that has
	// pushed knows for sure that a version is not there.
	for _, desc := range img.blobs {
		if _, err := loc.Registry.PushBlob(ctx, loc.Repository, desc, bytes.NewReader(img.content[desc.Digest])); err != nil {
			return Result{}, fmt.Errorf("push to %s: %w", r.Repository, err)
		}
	}
	there, err := loc.Registry.ResolveTag(ctx, loc.Repository, loc.Tag)
	switch {
	case err == nil && there.Digest != img.manifest.Digest:
		return Result{}, fmt.Errorf("%s:%s exists with other content: it has %s, and this is %s",
			r.Repository, loc.Tag, there.Digest, img.manifest.Digest)
	case err == nil:
		return r, nil
	case statusCode(err) != http.StatusNotFound:
		return Result{}, fmt.Errorf("ask for %s:%s: %w", r.Repository, loc.Tag, err)
	}
	_, err = loc.Registry.PushManifest(ctx, loc.Repository, loc.Tag, img.content[img.manifest.Digest], img.manifest.MediaType)
	if err != nil {
		return Result{}, fmt.Errorf("push %s:%s: %w", r.Repository, loc.Tag, err)
	}
	return r, nil
}

// statusCode returns the HTTP status that caused the error, or 0.
func statusCode(err error) int {
	if e, ok := errors.AsType[ociregistry.HTTPError](err); ok {
		return e.StatusCode()
	}
	return 0
}
