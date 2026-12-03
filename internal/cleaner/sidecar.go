package cleaner

import (
	"os"
	"path/filepath"
	"strings"
)

var videoExtensions = map[string]struct{}{
	".mkv":  {},
	".mp4":  {},
	".avi":  {},
	".mov":  {},
	".m4v":  {},
	".ts":   {},
	".m2ts": {},
	".wmv":  {},
	".webm": {},
	".iso":  {},
	".flv":  {},
	".mpg":  {},
	".mpeg": {},
	".ogm":  {},
}

var jellyfinArtSuffixes = []string{
	"-poster.",
	"-fanart.",
	"-thumb.",
	"-banner.",
	"-clearart.",
	"-clearlogo.",
	"-logo.",
	"-disc.",
	"-landscape.",
	"-backdrop.",
	"-trailer.",
}

// IsVideoFile reports whether name has a recognized video container extension.
func IsVideoFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	_, ok := videoExtensions[ext]
	return ok
}

func isTrailerOrSample(name string) bool {
	lower := strings.ToLower(name)
	stem := strings.TrimSuffix(lower, filepath.Ext(lower))
	return stem == "sample" ||
		strings.HasSuffix(stem, "-sample") ||
		strings.HasSuffix(stem, ".sample") ||
		strings.HasSuffix(stem, "-trailer") ||
		strings.HasSuffix(stem, ".trailer")
}

// FindMatchedFiles returns the media file itself plus sidecar files/trickplay directories
// in the same directory that belong specifically to mediaFilePath.
func FindMatchedFiles(mediaFilePath string) ([]string, error) {
	dir := filepath.Dir(mediaFilePath)
	base := filepath.Base(mediaFilePath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		return []string{mediaFilePath}, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	matched := make([]string, 0, 8)
	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(dir, name)

		if name == base {
			matched = append(matched, full)
			continue
		}

		// Match Jellyfin trickplay directory (<stem>.trickplay).
		if entry.IsDir() {
			if name == stem+".trickplay" {
				matched = append(matched, full)
			}
			continue
		}

		// Never match a different video file as a sidecar unless it's explicitly a trailer.
		if IsVideoFile(name) && !isTrailerOrSample(name) {
			continue
		}

		if matchesSidecarName(name, base, stem) {
			matched = append(matched, full)
		}
	}
	return matched, nil
}

func matchesSidecarName(name, base, stem string) bool {
	// Standard sidecars: <stem>.srt, <stem>.he.srt, <stem>.en.hi.srt, <stem>.nfo, <stem>.jpg
	if strings.HasPrefix(name, stem+".") {
		return true
	}

	// Hidden player/OS sidecars: .<base>.archos.resume.xml, .<stem>.nfo, ._<base>, ._<stem>.*
	if strings.HasPrefix(name, "."+base+".") || strings.HasPrefix(name, "."+stem+".") {
		return true
	}
	if name == "._"+base || strings.HasPrefix(name, "._"+stem+".") {
		return true
	}

	// Standard Jellyfin/Kodi stem-suffixed metadata/artwork (<stem>-poster.jpg, <stem>-thumb.jpg, ...).
	lower := strings.ToLower(name)
	lowerStem := strings.ToLower(stem)
	if strings.HasPrefix(lower, lowerStem) {
		rest := lower[len(lowerStem):]
		for _, suffix := range jellyfinArtSuffixes {
			if strings.HasPrefix(rest, suffix) {
				return true
			}
		}
	}

	return false
}

// countPrimaryVideosInDir counts distinct non-sample/non-trailer video files directly inside dir.
func countPrimaryVideosInDir(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if IsVideoFile(name) && !isTrailerOrSample(name) {
			count++
		}
	}
	return count, nil
}
