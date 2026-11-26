package tektonbundle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
)

// resolveFiles applies comma- or whitespace-separated context selections in order.
// Directories contribute their YAML files recursively; explicit files are included
// as given. A lone exclusion starts with all YAML files under source.
// Returned paths are relative to source and retain selection order and duplicates.
func resolveFiles(source *os.Root, context string) ([]string, error) {
	// split context by , or whitespace
	paths := strings.FieldsFunc(context, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})

	// context is only exclusion without a source. Use . as source -> !foo becomes '. !sub'
	if len(paths) == 1 && strings.HasPrefix(paths[0], "!") {
		paths = append([]string{"."}, paths...)
	}

	var selected []string
	for _, expression := range paths {
		path, exclude := strings.CutPrefix(expression, "!")
		if path == "" {
			return nil, errors.New("context exclusion must specify a path")
		}
		files, err := resolveContextPath(source, path)
		if exclude && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("resolving context path %q: %w", path, err)
		}
		if exclude {
			selected = slices.DeleteFunc(selected, func(file string) bool {
				return slices.Contains(files, file)
			})
		} else {
			selected = append(selected, files...)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no files matched context %q in source directory %q", context, source.Name())
	}
	return selected, nil
}

// resolveContextPath expands a literal path or glob and collects files from any
// matching directories. Hidden entries are skipped during glob expansion,
// explicitly named hidden files or directories still work.
func resolveContextPath(source *os.Root, selection string) ([]string, error) {
	if !filepath.IsLocal(selection) {
		return nil, errors.New("context path must be relative to and stay within the source directory")
	}
	path := filepath.Clean(selection)
	matches := []string{path}
	if _, err := source.Stat(path); err != nil {
		if !errors.Is(err, os.ErrNotExist) || !strings.ContainsAny(selection, "*?[") {
			return nil, err
		}
		base, pattern := doublestar.SplitPattern(filepath.ToSlash(path))
		matches, err = globContextPaths(source.FS(), filepath.FromSlash(base), pattern)
		if err != nil {
			return nil, err
		}
	}

	var files []string
	for _, match := range matches {
		info, err := source.Stat(match)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("context path %q is not a regular file", match)
			}
			files = append(files, match)
			continue
		}

		for _, pattern := range []string{"**/*.yaml", "**/*.yml"} {
			yamlFiles, err := globContextPaths(source.FS(), match, pattern, doublestar.WithFilesOnly())
			if err != nil {
				return nil, err
			}
			for _, file := range yamlFiles {
				info, err := source.Stat(file)
				if err != nil {
					return nil, err
				}
				if !info.Mode().IsRegular() {
					return nil, fmt.Errorf("context path %q is not a regular file", file)
				}
			}
			files = append(files, yamlFiles...)
		}
	}
	return files, nil
}

func globContextPaths(source fs.FS, base, pattern string, opts ...doublestar.GlobOption) ([]string, error) {
	// Preserve literal prefixes, including explicitly selected hidden directories.
	subtree, err := fs.Sub(source, filepath.ToSlash(base))
	if err != nil {
		return nil, err
	}
	opts = append(opts, doublestar.WithFailOnIOErrors(), doublestar.WithNoHidden())
	matches, err := doublestar.Glob(subtree, pattern, opts...)
	if err != nil {
		return nil, err
	}
	for i, match := range matches {
		matches[i] = filepath.Join(base, filepath.FromSlash(match))
	}
	return matches, nil
}
