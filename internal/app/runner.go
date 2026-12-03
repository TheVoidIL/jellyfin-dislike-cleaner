package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/cleaner"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/jellyfin"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/safety"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/server"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/state"
)

// Runner coordinates Jellyfin polling, grace-period tracking, safe deletion, and refresh.
type Runner struct {
	cfg        config.Config
	jf         *jellyfin.Client
	validator  *safety.Validator
	store      *state.Store
	stats      *server.Stats
	log        *slog.Logger
	httpClient *http.Client
	nowFn      func() time.Time
}

// NewRunner constructs a Runner.
func NewRunner(
	cfg config.Config,
	jf *jellyfin.Client,
	validator *safety.Validator,
	store *state.Store,
	stats *server.Stats,
	log *slog.Logger,
) *Runner {
	return &Runner{
		cfg:        cfg,
		jf:         jf,
		validator:  validator,
		store:      store,
		stats:      stats,
		log:        log,
		httpClient: &http.Client{Timeout: cfg.RequestTimeout},
		nowFn:      time.Now,
	}
}

// RunOnce executes a single poll-evaluate-clean-refresh cycle.
func (r *Runner) RunOnce(ctx context.Context) error {
	now := r.nowFn().UTC()

	users, err := r.jf.ResolveUsers(ctx, r.cfg.TargetUsers)
	if err != nil {
		r.stats.UpdatePoll(0, 0, err)
		return fmt.Errorf("resolve target users: %w", err)
	}

	policy := jellyfin.DislikePolicy{
		MatchLikesFalse:    r.cfg.MatchLikesFalse,
		MaxRatingThreshold: r.cfg.MaxRatingThreshold,
		SkipFavorites:      r.cfg.SkipFavorites,
	}
	cleanOpts := cleaner.Options{
		AllowSeriesDelete:     r.cfg.AllowSeriesDelete,
		DeleteEmptySeasonDirs: r.cfg.DeleteEmptySeasonDirs,
		DeleteEmptySeriesDirs: r.cfg.DeleteEmptySeriesDirs,
	}

	seenKeys := make(map[string]struct{})
	polledUsers := make(map[string]struct{}, len(users))
	scannedCount := 0
	deletedCount := 0
	deletedSummaries := make([]string, 0)

	for _, user := range users {
		normUID := jellyfin.NormalizeID(user.ID)
		items, err := r.jf.ListItemsForUser(ctx, user.ID, r.cfg.ItemTypes)
		if err != nil {
			r.log.Error("failed to list Jellyfin items", "user", user.Name, "error", err)
			r.stats.UpdatePoll(scannedCount, deletedCount, err)
			return fmt.Errorf("list items for user %s: %w", user.Name, err)
		}
		polledUsers[normUID] = struct{}{}
		scannedCount += len(items)

		for _, item := range items {
			disliked, reason := jellyfin.IsDisliked(item, policy)
			if !disliked {
				continue
			}

			key := normUID + ":" + jellyfin.NormalizeID(item.ID)
			seenKeys[key] = struct{}{}

			entry, firstSeen := r.store.TrackPending(state.PendingEntry{
				Key:      key,
				UserID:   normUID,
				UserName: user.Name,
				ItemID:   item.ID,
				ItemName: item.Name,
				ItemType: item.Type,
				Reason:   reason,
				Path:     item.Path,
			}, now)

			if firstSeen {
				r.log.Info("disliked item queued",
					"user", user.Name,
					"item_id", item.ID,
					"item_name", item.Name,
					"item_type", item.Type,
					"reason", reason,
					"grace_period", r.cfg.GracePeriod.String(),
					"path", item.Path,
				)
				r.store.RecordEvent(state.ActionEvent{
					Timestamp: now,
					Action:    "queued",
					ItemID:    item.ID,
					ItemName:  item.Name,
					ItemType:  item.Type,
					User:      user.Name,
					Detail:    reason,
				})
			}

			elapsed := now.Sub(entry.FirstSeenAt)
			if elapsed < r.cfg.GracePeriod {
				r.log.Debug("waiting for grace period",
					"item_name", item.Name,
					"remaining", (r.cfg.GracePeriod - elapsed).Round(time.Second).String(),
				)
				continue
			}

			plan, err := cleaner.PlanDeletion(r.validator, item, cleanOpts)
			if err != nil {
				r.log.Error("deletion planning failed",
					"user", user.Name,
					"item_id", item.ID,
					"item_name", item.Name,
					"path", item.Path,
					"error", err,
				)
				r.store.RecordEvent(state.ActionEvent{
					Timestamp: now,
					Action:    "plan_error",
					ItemID:    item.ID,
					ItemName:  item.Name,
					ItemType:  item.Type,
					User:      user.Name,
					Detail:    err.Error(),
				})
				continue
			}

			if plan.Mode == "already_missing" {
				r.log.Info("disliked item already absent on disk; clearing from pending queue",
					"item_id", item.ID,
					"item_name", item.Name,
					"local_path", plan.LocalPath,
				)
				r.store.RemovePending(key)
				continue
			}

			if plan.Mode == "skipped" {
				if firstSeen {
					r.log.Info("disliked item skipped by policy",
						"item_id", item.ID,
						"item_name", item.Name,
						"item_type", item.Type,
						"skip_reason", plan.SkipReason,
					)
				}
				continue
			}

			res, err := cleaner.ExecutePlan(r.validator, plan, r.cfg.DryRun)
			if err != nil {
				r.log.Error("deletion execution failed",
					"item_id", item.ID,
					"item_name", item.Name,
					"error", err,
				)
				r.store.RecordEvent(state.ActionEvent{
					Timestamp: now,
					Action:    "delete_error",
					ItemID:    item.ID,
					ItemName:  item.Name,
					ItemType:  item.Type,
					User:      user.Name,
					Detail:    err.Error(),
				})
				continue
			}

			if r.cfg.DryRun {
				r.log.Info("[DRY-RUN] would delete disliked media",
					"user", user.Name,
					"item_id", item.ID,
					"item_name", item.Name,
					"item_type", item.Type,
					"mode", plan.Mode,
					"would_delete", res.Deleted,
					"would_prune_dirs", res.PrunedDirs,
				)
				if firstSeen || r.cfg.GracePeriod > 0 {
					r.store.RecordEvent(state.ActionEvent{
						Timestamp: now,
						Action:    "dry_run",
						ItemID:    item.ID,
						ItemName:  item.Name,
						ItemType:  item.Type,
						User:      user.Name,
						Detail:    strings.Join(res.Deleted, ", "),
					})
				}
				continue
			}

			if len(res.Deleted) > 0 {
				r.log.Info("deleted disliked media",
					"user", user.Name,
					"item_id", item.ID,
					"item_name", item.Name,
					"item_type", item.Type,
					"mode", plan.Mode,
					"deleted", res.Deleted,
					"pruned_dirs", res.PrunedDirs,
				)
				r.store.RemovePending(key)
				r.store.RecordEvent(state.ActionEvent{
					Timestamp: now,
					Action:    "deleted",
					ItemID:    item.ID,
					ItemName:  item.Name,
					ItemType:  item.Type,
					User:      user.Name,
					Detail:    strings.Join(res.Deleted, ", "),
				})
				deletedCount++
				deletedSummaries = append(deletedSummaries, fmt.Sprintf("%s (%s)", item.Name, item.Type))
			}
		}
	}

	// Cancel any pending entries whose dislike was cleared (or item disappeared from Jellyfin).
	for _, key := range r.store.PendingKeys() {
		if _, stillSeen := seenKeys[key]; stillSeen {
			continue
		}
		uid, _, ok := strings.Cut(key, ":")
		if !ok {
			continue
		}
		if _, polled := polledUsers[uid]; !polled {
			continue
		}
		if removed, ok := r.store.RemovePending(key); ok {
			r.log.Info("pending deletion cancelled (dislike cleared or item removed)",
				"user", removed.UserName,
				"item_id", removed.ItemID,
				"item_name", removed.ItemName,
				"item_type", removed.ItemType,
			)
			r.store.RecordEvent(state.ActionEvent{
				Timestamp: now,
				Action:    "cancelled",
				ItemID:    removed.ItemID,
				ItemName:  removed.ItemName,
				ItemType:  removed.ItemType,
				User:      removed.UserName,
			})
		}
	}

	if err := r.store.Save(); err != nil {
		r.log.Error("failed to persist state", "error", err)
	}

	if deletedCount > 0 && r.cfg.RefreshLibrary && !r.cfg.DryRun {
		if err := r.jf.TriggerLibraryRefresh(ctx); err != nil {
			r.log.Error("failed to trigger Jellyfin library refresh", "error", err)
			r.stats.UpdatePoll(scannedCount, deletedCount, err)
			return fmt.Errorf("trigger library refresh: %w", err)
		}
		r.log.Info("triggered Jellyfin library refresh", "deleted_items", deletedCount)
	}

	if deletedCount > 0 && r.cfg.NotifyURL != "" && !r.cfg.DryRun {
		r.sendNotification(ctx, deletedSummaries)
	}

	r.stats.UpdatePoll(scannedCount, deletedCount, nil)
	r.log.Debug("poll cycle finished", "scanned", scannedCount, "deleted", deletedCount)
	return nil
}

func (r *Runner) sendNotification(ctx context.Context, items []string) {
	payload := map[string]string{
		"title": "Jellyfin Dislike Cleaner",
		"body":  fmt.Sprintf("Deleted %d disliked item(s): %s", len(items), strings.Join(items, ", ")),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.cfg.NotifyURL, bytes.NewReader(raw))
	if err != nil {
		r.log.Warn("failed to build notification request", "error", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		r.log.Warn("notification delivery failed", "error", err)
		return
	}
	_ = resp.Body.Close()
}
