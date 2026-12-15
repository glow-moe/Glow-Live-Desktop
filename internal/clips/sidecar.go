package clips

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// The clips folder shows only what the member made: the videos (<id>.mp4)
// and the screenshots (<id>.jpg). What the app keeps beside each one (its
// .json, and a clip's small picture) sits in a hidden ".glow" folder inside
// it (Sam 12-15). Folders from earlier builds move over the first time the
// app lists them.
const sideDir = ".glow"

func metaFile(dir, id string) string { return filepath.Join(dir, sideDir, id+".json") }

// thumbFile is a clip's small picture, or a screenshot itself.
func thumbFile(dir, id, kind string) string {
	if kind == "shot" {
		return filepath.Join(dir, id+".jpg")
	}
	return filepath.Join(dir, sideDir, id+".jpg")
}

// mediaFile is what the member made: the video, or the screenshot.
func mediaFile(dir, id, kind string) string {
	if kind == "shot" {
		return filepath.Join(dir, id+".jpg")
	}
	return filepath.Join(dir, id+".mp4")
}

// ensureSideDir makes the hidden folder.
func ensureSideDir(dir string) error {
	p := filepath.Join(dir, sideDir)
	if err := os.MkdirAll(p, 0o755); err != nil {
		return err
	}
	hidePath(p)
	return nil
}

// removeClipFiles takes a clip or a screenshot away, sidecars and all.
func removeClipFiles(dir, id string) {
	for _, p := range []string{
		filepath.Join(dir, id+".mp4"), filepath.Join(dir, id+".jpg"),
		filepath.Join(dir, sideDir, id+".json"), filepath.Join(dir, sideDir, id+".jpg"),
	} {
		_ = os.Remove(p)
	}
}

// moveOldSidecars moves .json files (and clips' small pictures) an earlier
// build left in the folder itself into the hidden one.
func moveOldSidecars(dir string, ents []os.DirEntry) {
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var meta clipMeta
		if json.Unmarshal(b, &meta) != nil {
			continue // not one of ours
		}
		if ensureSideDir(dir) != nil {
			return
		}
		if os.Rename(filepath.Join(dir, name), metaFile(dir, id)) != nil {
			continue
		}
		if meta.Kind != "shot" {
			_ = os.Rename(filepath.Join(dir, id+".jpg"), thumbFile(dir, id, ""))
		}
	}
}
