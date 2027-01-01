// Copyright 2026 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/prometheus-community/json_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func postReload(t *testing.T, h http.HandlerFunc, method string) int {
	t.Helper()
	recorder := httptest.NewRecorder()
	h(recorder, httptest.NewRequest(method, "http://example.com/-/reload", nil))
	return recorder.Result().StatusCode
}

func TestReloadHandler(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	reg := prometheus.NewRegistry()
	sc := config.NewSafeConfig(reg)
	logger := promslog.NewNopLogger()
	h := reloadHandler(sc, path, logger)

	writeConfig(t, path, "modules:\n  first: {}\n")
	if err := sc.ReloadConfig(path); err != nil {
		t.Fatal(err)
	}

	writeConfig(t, path, "modules:\n  second: {}\n")
	if code := postReload(t, h, http.MethodPost); code != http.StatusOK {
		t.Fatalf("reload returned %d, want 200", code)
	}
	if _, ok := sc.Get().Modules["second"]; !ok {
		t.Fatalf("new config not loaded: %v", sc.Get().Modules)
	}
	if _, ok := sc.Get().Modules["first"]; ok {
		t.Fatalf("old module still present: %v", sc.Get().Modules)
	}

	if code := postReload(t, h, http.MethodGet); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET returned %d, want 405", code)
	}

	writeConfig(t, path, "modules: [\n")
	if code := postReload(t, h, http.MethodPost); code != http.StatusInternalServerError {
		t.Fatalf("bad config reload returned %d, want 500", code)
	}
	if _, ok := sc.Get().Modules["second"]; !ok {
		t.Fatalf("previous config lost after failed reload: %v", sc.Get().Modules)
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "json_exporter_config_last_reload_successful" {
			if v := mf.GetMetric()[0].GetGauge().GetValue(); v != 0 {
				t.Fatalf("config_last_reload_successful = %v after a failed reload, want 0", v)
			}
			return
		}
	}
	t.Fatal("json_exporter_config_last_reload_successful not registered")
}

// Probes running while the config is reloaded, successfully or not, keep
// returning the expected metrics. Run with -race.
func TestProbeDuringReload(t *testing.T) {
	good, err := os.ReadFile("../test/config/good.yml")
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile("../test/response/good.txt")
	if err != nil {
		t.Fatal(err)
	}
	configs := []string{
		string(good),
		string(good) + "  extra: {}\n",
		"modules: [\n",
	}

	path := filepath.Join(t.TempDir(), "config.yml")
	writeConfig(t, path, configs[0])
	sc := config.NewSafeConfig(prometheus.NewRegistry())
	if err := sc.ReloadConfig(path); err != nil {
		t.Fatal(err)
	}

	target := httptest.NewServer(http.FileServer(http.Dir("../test")))
	defer target.Close()
	logger := promslog.NewNopLogger()

	done := make(chan struct{})
	reloaded := make(chan struct{})
	go func() {
		defer close(reloaded)
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			writeConfig(t, path, configs[i%len(configs)])
			_ = sc.ReloadConfig(path)
		}
	}()

	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				req := httptest.NewRequest("GET", "http://example.com/probe?module=default&target="+target.URL+"/serve/good.json", nil)
				recorder := httptest.NewRecorder()
				probeHandler(recorder, req, logger, sc.Get())
				body, _ := io.ReadAll(recorder.Result().Body)
				if string(body) != string(expected) {
					errs <- string(body)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(done)
	<-reloaded
	close(errs)
	for body := range errs {
		t.Errorf("unexpected probe response during reload:\n%s", body)
	}
}
