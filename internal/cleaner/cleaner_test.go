package cleaner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/jellyfin"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/safety"
)

func setupTestMediaValidator(t *testing.T) (string, string, string, *safety.Validator) {
	t.Helper()
	base := t.TempDir()
	movies := filepath.Join(base, "Movies")
	portMovies := filepath.Join(base, "PortMovies")
	tv := filepath.Join(base, "TV")
	for _, d := range []string{movies, portMovies, tv} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	v, err := safety.NewValidator([]config.PathMapping{
		{JellyfinPrefix: "/media/Movies", LocalPrefix: movies},
		{JellyfinPrefix: "/media_alt/Movies", LocalPrefix: portMovies},
		{JellyfinPrefix: "/media/TV", LocalPrefix: tv},
	}, []string{movies, portMovies, tv})
	if err != nil {
		t.Fatal(err)
	}
	return movies, portMovies, tv, v
}

func mustWrite(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestMovieDedicatedFolderDeletion(t *testing.T) {
	movies, _, _, v := setupTestMediaValidator(t)
	movieDir := filepath.Join(movies, "In The Grey (2026)")
	video := filepath.Join(movieDir, "In.The.Grey.2026.mp4")
	sub := filepath.Join(movieDir, "Subs", "en.srt")
	nfo := filepath.Join(movieDir, "WWW.VPPV.LA.txt")
	mustWrite(t, video)
	mustWrite(t, sub)
	mustWrite(t, nfo)

	plan, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "m1", Name: "In The Grey", Type: "Movie",
		Path: "/media/Movies/In The Grey (2026)/In.The.Grey.2026.mp4",
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "movie_folder" {
		t.Fatalf("expected movie_folder, got %s", plan.Mode)
	}
	if _, err := ExecutePlan(v, plan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(movieDir); !os.IsNotExist(err) {
		t.Fatalf("expected movie folder to be removed")
	}
	if _, err := os.Stat(movies); err != nil {
		t.Fatalf("movies root must remain intact: %v", err)
	}
}

func TestLooseMovieInRootDeletesOnlyVideoAndMatchedSidecars(t *testing.T) {
	_, portMovies, _, v := setupTestMediaValidator(t)
	blade := filepath.Join(portMovies, "Blade Trinity (2004).mkv")
	bladeSrt := filepath.Join(portMovies, "Blade Trinity (2004).he.srt")
	bladeArchos := filepath.Join(portMovies, ".Blade Trinity (2004).mkv.93.archos.resume.xml")
	other := filepath.Join(portMovies, "Project.Hail.Mary.2026.mp4")
	otherSrt := filepath.Join(portMovies, "Project.Hail.Mary.2026.he.srt")
	for _, f := range []string{blade, bladeSrt, bladeArchos, other, otherSrt} {
		mustWrite(t, f)
	}

	plan, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "m2", Name: "Blade Trinity", Type: "Movie",
		Path: "/media_alt/Movies/Blade Trinity (2004).mkv",
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "movie_file_and_sidecars" {
		t.Fatalf("expected movie_file_and_sidecars, got %s", plan.Mode)
	}
	if _, err := ExecutePlan(v, plan, false); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{blade, bladeSrt, bladeArchos} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted", gone)
		}
	}
	for _, kept := range []string{portMovies, other, otherSrt} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to remain intact: %v", kept, err)
		}
	}
}

func TestEpisodeDeletionNeverDeletesSeriesUnlessExplicitlyConfigured(t *testing.T) {
	_, _, tv, v := setupTestMediaValidator(t)
	showDir := filepath.Join(tv, "Mayday")
	seasonDir := filepath.Join(showDir, "Season 26")
	ep1 := filepath.Join(seasonDir, "Mayday S26E03.mkv")
	ep1Srt := filepath.Join(seasonDir, "Mayday S26E03.he.srt")
	mustWrite(t, ep1)
	mustWrite(t, ep1Srt)

	opts := Options{
		AllowSeriesDelete:     true,
		DeleteEmptySeasonDirs: true,
		DeleteEmptySeriesDirs: false,
	}
	plan, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "e1", Name: "Ep 3", Type: "Episode",
		Path: "/media/TV/Mayday/Season 26/Mayday S26E03.mkv",
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecutePlan(v, plan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ep1); !os.IsNotExist(err) {
		t.Fatalf("episode video should be deleted")
	}
	if _, err := os.Stat(seasonDir); !os.IsNotExist(err) {
		t.Fatalf("empty season dir should be pruned")
	}
	if _, err := os.Stat(showDir); err != nil {
		t.Fatalf("series folder MUST remain when DeleteEmptySeriesDirs=false: %v", err)
	}
}

func TestEpisodeInFlatShowDirPreservesOtherEpisodesAndShowDir(t *testing.T) {
	_, _, tv, v := setupTestMediaValidator(t)
	showDir := filepath.Join(tv, "Banshee")
	ep1 := filepath.Join(showDir, "Banshee.S01e01.mkv")
	ep1Srt := filepath.Join(showDir, "Banshee.S01e01.en.srt")
	ep2 := filepath.Join(showDir, "Banshee.S01e02.mkv")
	mustWrite(t, ep1)
	mustWrite(t, ep1Srt)
	mustWrite(t, ep2)

	plan, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "e1", Name: "Pilot", Type: "Episode",
		Path: "/media/TV/Banshee/Banshee.S01e01.mkv",
	}, Options{DeleteEmptySeasonDirs: true, DeleteEmptySeriesDirs: false})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecutePlan(v, plan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ep1); !os.IsNotExist(err) {
		t.Fatalf("ep1 should be deleted")
	}
	if _, err := os.Stat(ep1Srt); !os.IsNotExist(err) {
		t.Fatalf("ep1Srt should be deleted")
	}
	if _, err := os.Stat(ep2); err != nil {
		t.Fatalf("ep2 must remain intact: %v", err)
	}
}

func TestSeriesDeletionRequiresFlagAndDepthOne(t *testing.T) {
	_, _, tv, v := setupTestMediaValidator(t)
	showDir := filepath.Join(tv, "12 12 12")
	ep := filepath.Join(showDir, "Season 1", "ep1.mkv")
	mustWrite(t, ep)

	// Disallowed when AllowSeriesDelete=false
	planSkipped, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "s1", Name: "12 12 12", Type: "Series", Path: "/media/TV/12 12 12",
	}, Options{AllowSeriesDelete: false})
	if err != nil || planSkipped.Mode != "skipped" {
		t.Fatalf("expected skipped series plan, got %+v err=%v", planSkipped, err)
	}

	// Allowed when AllowSeriesDelete=true
	plan, err := PlanDeletion(v, jellyfin.MediaItem{
		ID: "s1", Name: "12 12 12", Type: "Series", Path: "/media/TV/12 12 12",
	}, Options{AllowSeriesDelete: true})
	if err != nil || plan.Mode != "series_folder" {
		t.Fatalf("expected series_folder, got %+v err=%v", plan, err)
	}
	if _, err := ExecutePlan(v, plan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(showDir); !os.IsNotExist(err) {
		t.Fatalf("expected showDir to be deleted")
	}
}
