package cleaner

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/jellyfin"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/safety"
)

// Options controls deletion scope and safety constraints.
type Options struct {
	AllowSeriesDelete     bool
	DeleteEmptySeasonDirs bool
	DeleteEmptySeriesDirs bool
}

// DeletionPlan describes the validated filesystem operations for one disliked item.
type DeletionPlan struct {
	Item              jellyfin.MediaItem `json:"item"`
	LocalPath         string             `json:"local_path"`
	AllowedRoot       string             `json:"allowed_root"`
	Mode              string             `json:"mode"`
	SkipReason        string             `json:"skip_reason,omitempty"`
	DeletePaths       []string           `json:"delete_paths,omitempty"`
	RemoveDirsIfEmpty []string           `json:"remove_dirs_if_empty,omitempty"`
}

// DeletionResult records what was actually removed (or would be removed in dry-run).
type DeletionResult struct {
	Plan        *DeletionPlan `json:"plan"`
	DryRun      bool          `json:"dry_run"`
	Deleted     []string      `json:"deleted,omitempty"`
	PrunedDirs  []string      `json:"pruned_dirs,omitempty"`
	MissingFile bool          `json:"missing_file"`
}

// PlanDeletion maps a Jellyfin item to host paths and builds a validated deletion plan.
func PlanDeletion(validator *safety.Validator, item jellyfin.MediaItem, opts Options) (*DeletionPlan, error) {
	localPath, err := validator.MapJellyfinPath(item.Path)
	if err != nil {
		return nil, fmt.Errorf("map path for %s (%s): %w", item.Name, item.Type, err)
	}

	plan := &DeletionPlan{
		Item:      item,
		LocalPath: localPath,
	}

	info, err := os.Lstat(localPath)
	if err != nil {
		if os.IsNotExist(err) {
			plan.Mode = "already_missing"
			return plan, nil
		}
		return nil, fmt.Errorf("stat %q: %w", localPath, err)
	}

	allowedRoot, cleanTarget, err := validator.EnsureAllowedTarget(localPath)
	if err != nil {
		return nil, err
	}
	plan.LocalPath = cleanTarget
	plan.AllowedRoot = allowedRoot

	switch item.Type {
	case "Series":
		return planSeriesDeletion(validator, plan, info, opts)
	case "Movie":
		return planMovieDeletion(validator, plan, info)
	case "Episode":
		return planEpisodeDeletion(validator, plan, info, opts)
	default:
		plan.Mode = "skipped"
		plan.SkipReason = fmt.Sprintf("unsupported item type %q", item.Type)
		return plan, nil
	}
}

func planSeriesDeletion(validator *safety.Validator, plan *DeletionPlan, info os.FileInfo, opts Options) (*DeletionPlan, error) {
	if !opts.AllowSeriesDelete {
		plan.Mode = "skipped"
		plan.SkipReason = "ALLOW_SERIES_DELETE=false"
		return plan, nil
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("series target %q is not a directory", plan.LocalPath)
	}
	depth, err := safety.DepthUnderRoot(plan.AllowedRoot, plan.LocalPath)
	if err != nil {
		return nil, err
	}
	if depth != 1 {
		return nil, fmt.Errorf("refusing series deletion for %q at depth %d under root %q (must be depth 1)", plan.LocalPath, depth, plan.AllowedRoot)
	}
	plan.Mode = "series_folder"
	plan.DeletePaths = []string{plan.LocalPath}
	return plan, nil
}

func planMovieDeletion(validator *safety.Validator, plan *DeletionPlan, info os.FileInfo) (*DeletionPlan, error) {
	if info.IsDir() {
		plan.Mode = "movie_folder"
		plan.DeletePaths = []string{plan.LocalPath}
		return plan, nil
	}

	parentDir := filepath.Dir(plan.LocalPath)
	if !validator.IsAllowedRoot(parentDir) {
		videoCount, err := countPrimaryVideosInDir(parentDir)
		if err != nil {
			return nil, fmt.Errorf("inspect movie folder %q: %w", parentDir, err)
		}
		if videoCount <= 1 {
			if _, cleanDir, err := validator.EnsureAllowedTarget(parentDir); err == nil {
				plan.Mode = "movie_folder"
				plan.DeletePaths = []string{cleanDir}
				return plan, nil
			}
		}
	}

	matched, err := FindMatchedFiles(plan.LocalPath)
	if err != nil {
		return nil, fmt.Errorf("find sidecars for %q: %w", plan.LocalPath, err)
	}
	plan.Mode = "movie_file_and_sidecars"
	plan.DeletePaths = matched
	return plan, nil
}

func planEpisodeDeletion(validator *safety.Validator, plan *DeletionPlan, info os.FileInfo, opts Options) (*DeletionPlan, error) {
	if info.IsDir() {
		return nil, fmt.Errorf("refusing episode deletion because path %q is a directory", plan.LocalPath)
	}

	matched, err := FindMatchedFiles(plan.LocalPath)
	if err != nil {
		return nil, fmt.Errorf("find episode sidecars for %q: %w", plan.LocalPath, err)
	}
	plan.Mode = "episode_file_and_sidecars"
	plan.DeletePaths = matched

	parentDir := filepath.Dir(plan.LocalPath)
	if validator.IsAllowedRoot(parentDir) {
		return plan, nil
	}

	depth, err := safety.DepthUnderRoot(plan.AllowedRoot, parentDir)
	if err != nil {
		return nil, err
	}

	// Depth >= 2 means Season folder (or deeper) inside a Series folder.
	if depth >= 2 && opts.DeleteEmptySeasonDirs {
		plan.RemoveDirsIfEmpty = append(plan.RemoveDirsIfEmpty, parentDir)
		if opts.DeleteEmptySeriesDirs {
			grandParent := filepath.Dir(parentDir)
			if gpDepth, err := safety.DepthUnderRoot(plan.AllowedRoot, grandParent); err == nil && gpDepth == 1 {
				plan.RemoveDirsIfEmpty = append(plan.RemoveDirsIfEmpty, grandParent)
			}
		}
	} else if depth == 1 && opts.DeleteEmptySeriesDirs {
		// Flat series folder containing episodes directly: only remove if explicitly allowed.
		plan.RemoveDirsIfEmpty = append(plan.RemoveDirsIfEmpty, parentDir)
	}

	return plan, nil
}

// ExecutePlan runs (or simulates when dryRun=true) the validated DeletionPlan.
func ExecutePlan(validator *safety.Validator, plan *DeletionPlan, dryRun bool) (*DeletionResult, error) {
	res := &DeletionResult{
		Plan:   plan,
		DryRun: dryRun,
	}

	if plan.Mode == "already_missing" {
		res.MissingFile = true
		return res, nil
	}
	if plan.Mode == "skipped" {
		return res, nil
	}

	// Defense-in-depth: validate every single target path right before deleting.
	for _, p := range plan.DeletePaths {
		if _, _, err := validator.EnsureAllowedTarget(p); err != nil {
			return res, fmt.Errorf("safety check blocked deletion of %q: %w", p, err)
		}
	}
	for _, d := range plan.RemoveDirsIfEmpty {
		if _, _, err := validator.EnsureAllowedTarget(d); err != nil {
			return res, fmt.Errorf("safety check blocked directory prune of %q: %w", d, err)
		}
	}

	if dryRun {
		res.Deleted = append(res.Deleted, plan.DeletePaths...)
		res.PrunedDirs = append(res.PrunedDirs, plan.RemoveDirsIfEmpty...)
		return res, nil
	}

	for _, p := range plan.DeletePaths {
		if err := os.RemoveAll(p); err != nil {
			return res, fmt.Errorf("remove %q: %w", p, err)
		}
		res.Deleted = append(res.Deleted, p)
	}

	for _, d := range plan.RemoveDirsIfEmpty {
		entries, err := os.ReadDir(d)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return res, fmt.Errorf("read dir %q: %w", d, err)
		}
		if len(entries) == 0 {
			if err := os.Remove(d); err != nil && !os.IsNotExist(err) {
				return res, fmt.Errorf("remove empty dir %q: %w", d, err)
			}
			res.PrunedDirs = append(res.PrunedDirs, d)
		}
	}

	return res, nil
}
