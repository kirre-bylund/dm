package devenv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Load walks up from dir to the first .dm/dev.kdl, parses it, and returns the
// declaration with the repo directory that holds it. Every task's cwd is
// resolved against that directory, so the caller starts a task wherever the
// caller stands.
//
// No declaration in dir or any parent is os.ErrNotExist, wrapped with the path
// dm looked for.
func Load(dir string) (File, string, error) {
	path, err := find(dir)
	if err != nil {
		return File{}, "", err
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return File{}, "", err
	}
	f, err := parse(string(src))
	if err != nil {
		return File{}, "", fmt.Errorf("%s: %w", path, err)
	}
	root := filepath.Dir(filepath.Dir(path))
	resolveCwd(&f, root)
	return f, root, nil
}

// find returns the declaration dm reads from dir, walking up to the filesystem
// root.
func find(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for at := abs; ; at = filepath.Dir(at) {
		path := filepath.Join(at, filepath.FromSlash(FilePath))
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(at) == at {
			return "", fmt.Errorf("no %s from %s up to the filesystem root: %w", FilePath, abs, os.ErrNotExist)
		}
	}
}

// resolveCwd turns every declared cwd into a path the command can enter:
// relative declarations are relative to root, absolute ones stand as written.
func resolveCwd(f *File, root string) {
	for i := range f.Tasks {
		if cwd := f.Tasks[i].Cwd; !filepath.IsAbs(cwd) {
			f.Tasks[i].Cwd = filepath.Join(root, cwd)
		}
	}
}
