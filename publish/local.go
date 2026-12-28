package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modfile"
	"cuelang.org/go/mod/module"
)

// metaPackageKey is the field of custom, in the module file of a meta-package,
// that has the versions and digests that were tested. holos module check reads it.
const metaPackageKey = "holos.run/meta-package@v0"

// localRegistry is a registry in front of another one.
type localRegistry struct {
	modconfig.Registry
	packages string                    // the directory that has the packages
	tested   map[module.Version]string // the digest of each module that was tested
}

// LocalRegistry returns the registry for a check of the package in dir. A module
// that the package tested comes from the directory beside dir when it has the same
// digest there. So a meta-package can be checked before the packages that it pulls
// in are released. Any other module comes from the registry, in the form of
// $CUE_REGISTRY.
func LocalRegistry(dir, registry string) (modconfig.Registry, error) {
	reg, err := modconfig.NewRegistry(&modconfig.Config{CUERegistry: registry, ClientType: "holospkg"})
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	file, err := readModuleFile(dir)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(file.Custom[metaPackageKey])
	if err != nil {
		return nil, err
	}
	var meta struct {
		Components map[string]struct {
			Tested struct{ Version, Digest string }
		}
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, fmt.Errorf("bad %s: %w", metaPackageKey, err)
	}
	tested := map[module.Version]string{}
	for path, c := range meta.Components {
		mv, err := module.NewVersion(path, c.Tested.Version)
		if err != nil {
			return nil, fmt.Errorf("bad %s: %w", metaPackageKey, err)
		}
		tested[mv] = c.Tested.Digest
	}
	return localRegistry{Registry: reg, packages: filepath.Dir(dir), tested: tested}, nil
}

func (l localRegistry) ModFile(ctx context.Context, mv module.Version) (*modfile.File, error) {
	if dir, ok := l.find(ctx, mv); ok {
		return readModuleFile(dir)
	}
	return l.Registry.ModFile(ctx, mv)
}

func (l localRegistry) Fetch(ctx context.Context, mv module.Version) (module.SourceLoc, error) {
	if dir, ok := l.find(ctx, mv); ok {
		return module.SourceLoc{FS: module.OSDirFS(dir), Dir: "."}, nil
	}
	return l.Registry.Fetch(ctx, mv)
}

// find returns the directory that has the module with the digest that was tested.
func (l localRegistry) find(ctx context.Context, mv module.Version) (string, bool) {
	dir := filepath.Join(l.packages, path.Base(mv.BasePath()))
	if local, err := moduleVersion(dir, mv.Version()); err != nil || local != mv {
		return "", false
	}
	img, err := build(ctx, dir, mv)
	return dir, err == nil && string(img.manifest.Digest) == l.tested[mv]
}

func readModuleFile(dir string) (*modfile.File, error) {
	name := filepath.Join(dir, "cue.mod", "module.cue")
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return modfile.Parse(b, name)
}
