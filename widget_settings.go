package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
)

const widgetSettingsVersion = 1

// widgetSettings remembers whether the user last left Spark collapsed into its floating
// widget and its screen coordinates so restarts open in the exact same mode and place.
type widgetSettings struct {
	Version     int  `json:"version"`
	Collapsed   bool `json:"collapsed"`
	HasPosition bool `json:"has_position,omitempty"`
	X           int  `json:"x,omitempty"`
	Y           int  `json:"y,omitempty"`
}

func widgetSettingsPath(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "spark", "widget.json")
}

func readWidgetSettings(path string) (widgetSettings, error) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return widgetSettings{Version: widgetSettingsVersion}, nil
	case err != nil:
		return widgetSettings{}, err
	}
	var file widgetSettings
	if err := json.Unmarshal(data, &file); err != nil {
		return widgetSettings{}, fmt.Errorf("not a widget file: %w", err)
	}
	if file.Version != widgetSettingsVersion {
		return widgetSettings{}, fmt.Errorf("widget file version %d, want %d", file.Version, widgetSettingsVersion)
	}
	return file, nil
}

func loadWidgetSettings(path string) widgetSettings {
	settings, err := readWidgetSettings(path)
	if err != nil {
		log.Printf("[Widget] reading %s failed, starting expanded: %v", path, err)
		return widgetSettings{Version: widgetSettingsVersion}
	}
	return settings
}

func saveWidgetSettings(path string, settings widgetSettings) error {
	if path == "" {
		return errors.New("no widget file to write")
	}
	settings.Version = widgetSettingsVersion
	return saveJSONAtomic(path, ".widget-*.json", settings)
}

// widgetWriter serializes background writes of widgetSettings so mode toggles never race on
// disk or block the UI thread.
type widgetWriter struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	running bool
	hasNext bool
	path    string
	next    widgetSettings
}

func (w *widgetWriter) save(path string, settings widgetSettings, async bool) {
	if path == "" {
		return
	}
	if !async {
		w.wg.Wait()
		if err := saveWidgetSettings(path, settings); err != nil {
			log.Printf("[Widget] saving %s failed: %v", path, err)
		}
		return
	}
	w.mu.Lock()
	w.path = path
	w.next = settings
	w.hasNext = true
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.wg.Done()
		for {
			w.mu.Lock()
			if !w.hasNext {
				w.running = false
				w.mu.Unlock()
				return
			}
			p, s := w.path, w.next
			w.hasNext = false
			w.mu.Unlock()

			if err := saveWidgetSettings(p, s); err != nil {
				log.Printf("[Widget] saving %s failed: %v", p, err)
			}
		}
	}()
}

func (w *widgetWriter) wait() {
	w.wg.Wait()
}
