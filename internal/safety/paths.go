package safety

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
)

type rootPair struct {
	lexical  string
	resolved string
}

// Validator enforces strict Jellyfin-to-local path mapping and root allowlisting.
type Validator struct {
	mappings []config.PathMapping
	roots    []rootPair
}

// NewValidator creates a Validator from configured path mappings and allowed roots.
func NewValidator(mappings []config.PathMapping, allowedRoots []string) (*Validator, error) {
	if len(mappings) == 0 {
		return nil, errors.New("no path mappings configured")
	}
	if len(allowedRoots) == 0 {
		return nil, errors.New("no allowed roots configured")
	}

	sortedMappings := make([]config.PathMapping, len(mappings))
	copy(sortedMappings, mappings)
	for i := range sortedMappings {
		jf := path.Clean(strings.TrimSpace(sortedMappings[i].JellyfinPrefix))
		loc := filepath.Clean(strings.TrimSpace(sortedMappings[i].LocalPrefix))
		if !strings.HasPrefix(jf, "/") || jf == "/" {
			return nil, fmt.Errorf("invalid jellyfin prefix %q", sortedMappings[i].JellyfinPrefix)
		}
		if !filepath.IsAbs(loc) || loc == string(filepath.Separator) {
			return nil, fmt.Errorf("invalid local prefix %q", sortedMappings[i].LocalPrefix)
		}
		sortedMappings[i] = config.PathMapping{
			JellyfinPrefix: jf,
			LocalPrefix:    loc,
		}
	}
	// Longest JellyfinPrefix first for deterministic prefix matching.
	sort.Slice(sortedMappings, func(i, j int) bool {
		return len(sortedMappings[i].JellyfinPrefix) > len(sortedMappings[j].JellyfinPrefix)
	})

	roots := make([]rootPair, 0, len(allowedRoots))
	seen := make(map[string]struct{}, len(allowedRoots))
	for _, r := range allowedRoots {
		clean := filepath.Clean(strings.TrimSpace(r))
		if !filepath.IsAbs(clean) || clean == string(filepath.Separator) {
			return nil, fmt.Errorf("allowed root %q must be a non-root absolute path", r)
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		resolved, err := filepath.EvalSymlinks(clean)
		if err != nil {
			// If root does not exist yet at startup, keep lexical path; target checks will fail safely.
			resolved = clean
		}
		roots = append(roots, rootPair{lexical: clean, resolved: filepath.Clean(resolved)})
	}

	return &Validator{
		mappings: sortedMappings,
		roots:    roots,
	}, nil
}

// MapJellyfinPath maps a Jellyfin-reported path onto the local filesystem and validates
// that the mapped path stays lexically inside an allowed root.
func (v *Validator) MapJellyfinPath(rawJellyfinPath string) (string, error) {
	if strings.TrimSpace(rawJellyfinPath) == "" {
		return "", errors.New("empty jellyfin path")
	}
	if !strings.HasPrefix(rawJellyfinPath, "/") {
		return "", fmt.Errorf("jellyfin path %q must be absolute", rawJellyfinPath)
	}
	if slices.Contains(strings.Split(rawJellyfinPath, "/"), "..") {
		return "", fmt.Errorf("jellyfin path %q contains disallowed '..' segment", rawJellyfinPath)
	}

	cleaned := path.Clean(rawJellyfinPath)
	for _, m := range v.mappings {
		if cleaned == m.JellyfinPrefix || strings.HasPrefix(cleaned, m.JellyfinPrefix+"/") {
			rel := strings.TrimPrefix(cleaned, m.JellyfinPrefix)
			rel = strings.TrimPrefix(rel, "/")
			mapped := m.LocalPrefix
			if rel != "" {
				mapped = filepath.Join(m.LocalPrefix, filepath.FromSlash(rel))
			}
			mapped = filepath.Clean(mapped)
			if _, ok := v.findLexicalRoot(mapped, false); !ok {
				return "", fmt.Errorf("mapped path %q is not strictly inside any allowed root", mapped)
			}
			return mapped, nil
		}
	}
	return "", fmt.Errorf("jellyfin path %q does not match any configured PATH_MAPPINGS prefix", rawJellyfinPath)
}

// IsAllowedRoot reports whether dir matches any configured allowed root (lexically or via symlink).
func (v *Validator) IsAllowedRoot(dir string) bool {
	clean := filepath.Clean(dir)
	resolved, err := filepath.EvalSymlinks(clean)
	if err == nil {
		resolved = filepath.Clean(resolved)
	}
	for _, r := range v.roots {
		if clean == r.lexical || clean == r.resolved {
			return true
		}
		if err == nil && (resolved == r.lexical || resolved == r.resolved) {
			return true
		}
	}
	return false
}

// EnsureAllowedTarget verifies that target exists, is not an allowed root itself,
// and resolves (including symlinks) strictly inside an allowed root.
func (v *Validator) EnsureAllowedTarget(target string) (allowedRoot string, cleanTarget string, err error) {
	if strings.TrimSpace(target) == "" {
		return "", "", errors.New("empty target path")
	}
	clean := filepath.Clean(target)
	if !filepath.IsAbs(clean) || clean == string(filepath.Separator) {
		return "", "", fmt.Errorf("target %q must be a non-root absolute path", target)
	}
	if v.IsAllowedRoot(clean) {
		return "", "", fmt.Errorf("refusing operation on allowed root itself: %q", clean)
	}

	info, err := os.Lstat(clean)
	if err != nil {
		return "", "", err
	}

	lexicalRoot, ok := v.findLexicalRoot(clean, false)
	if !ok {
		return "", "", fmt.Errorf("target %q is outside all allowed roots", clean)
	}

	// Ensure parent directory resolves inside the allowed root (blocks symlink parent escapes).
	parentReal, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return "", "", fmt.Errorf("resolve parent of %q: %w", clean, err)
	}
	if _, ok := v.findResolvedRoot(filepath.Clean(parentReal), true); !ok {
		return "", "", fmt.Errorf("parent directory %q resolves outside allowed roots (%q)", filepath.Dir(clean), parentReal)
	}

	// Ensure target itself does not resolve outside allowed roots.
	targetReal, err := filepath.EvalSymlinks(clean)
	if err != nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("broken or unresolvable symlink %q is not permitted: %w", clean, err)
		}
		return "", "", fmt.Errorf("resolve target %q: %w", clean, err)
	}
	if _, ok := v.findResolvedRoot(filepath.Clean(targetReal), false); !ok {
		return "", "", fmt.Errorf("target %q resolves outside allowed roots (%q)", clean, targetReal)
	}

	return lexicalRoot, clean, nil
}

// DepthUnderRoot returns the number of path components target sits below root.
func DepthUnderRoot(root, target string) (int, error) {
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil {
		return 0, err
	}
	if rel == "." {
		return 0, nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, fmt.Errorf("path %q is outside root %q", cleanTarget, cleanRoot)
	}
	return len(strings.Split(rel, string(filepath.Separator))), nil
}

func (v *Validator) findLexicalRoot(candidate string, allowEqual bool) (string, bool) {
	for _, r := range v.roots {
		if isWithin(r.lexical, candidate, allowEqual) {
			return r.lexical, true
		}
	}
	return "", false
}

func (v *Validator) findResolvedRoot(candidate string, allowEqual bool) (string, bool) {
	// Refresh root resolution dynamically in case an allowed root was created after startup.
	for _, r := range v.roots {
		resolvedRoot := r.resolved
		if fresh, err := filepath.EvalSymlinks(r.lexical); err == nil {
			resolvedRoot = filepath.Clean(fresh)
		}
		if isWithin(resolvedRoot, candidate, allowEqual) {
			return r.lexical, true
		}
	}
	return "", false
}

func isWithin(root, candidate string, allowEqual bool) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return allowEqual
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
