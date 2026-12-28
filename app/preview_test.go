package app

import (
	"fmt"
	"image"
	"testing"
	"time"

	"methotty/render"
)

func TestPreviewCacheEvictsOneLeastRecentlyUsed(t *testing.T) {
	a := &App{}
	for i := range previewCacheMax {
		path := fmt.Sprint(i)
		a.handlePreviewResult(previewResult{path: path})
		p := a.preview.cache[path]
		p.lastUsed = time.Unix(int64(i), 0)
		a.preview.cache[path] = p
	}
	a.setPreview("0")
	a.setPreview("")
	a.handlePreviewResult(previewResult{path: "new"})
	if len(a.preview.cache) != previewCacheMax {
		t.Fatal("cache not full after eviction")
	}
	if _, ok := a.preview.cache["1"]; ok {
		t.Fatal("least recently used entry retained")
	}
	if _, ok := a.preview.cache["0"]; !ok {
		t.Fatal("recently used entry evicted")
	}
	a.handlePreviewResult(previewResult{path: "new"})
	if len(a.preview.cache) != previewCacheMax {
		t.Fatal("updating a cache entry triggered eviction")
	}
}

func TestPaneChangeClearsPreviewWithoutUnderline(t *testing.T) {
	a := &App{hoverPane: &pane{}}
	a.preview.cache = map[string]preview{"image.png": {img: image.NewRGBA(image.Rect(0, 0, 1, 1))}}
	a.setPreview("image.png")
	if !a.updateHover(&pane{}, render.Position{}, 0, false) {
		t.Fatal("missing redraw when leaving preview")
	}
}
