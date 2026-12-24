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

package exporter

import (
	"bytes"
	"fmt"
	"log/slog"
	"math"
	"testing"

	"github.com/prometheus-community/json_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
)

func TestCollectNullValues(t *testing.T) {
	for _, scrapeType := range []config.ScrapeType{config.ValueScrape, config.ObjectScrape} {
		for _, allowMissingKey := range []bool{false, true} {
			for _, tc := range []struct {
				value     string
				want      float64
				wantError bool
			}{
				{value: "null"},
				{value: `"null"`, wantError: true},
				{value: "0", want: 0},
				{value: "42", want: 42},
				{value: "false", want: 0},
				{value: "true", want: 1},
				{value: `"NaN"`, want: math.NaN()},
			} {
				t.Run(fmt.Sprintf("%s/allow_missing_key=%t/%s", scrapeType, allowMissingKey, tc.value), func(t *testing.T) {
					var logs bytes.Buffer
					collector := JSONMetricCollector{
						JSONMetrics: []JSONMetric{{
							Desc:            prometheus.NewDesc("test_value", "Test value.", nil, nil),
							Type:            scrapeType,
							KeyJSONPath:     "{.value}",
							ValueJSONPath:   "{.value}",
							ValueType:       prometheus.GaugeValue,
							AllowMissingKey: allowMissingKey,
						}},
						Data:   []byte(fmt.Sprintf(`{"value":%s}`, tc.value)),
						Logger: slog.New(slog.NewTextHandler(&logs, nil)),
					}
					if scrapeType == config.ObjectScrape {
						collector.Data = []byte(fmt.Sprintf(`{"items":[{"value":null},{"value":%s}]}`, tc.value))
						collector.JSONMetrics[0].KeyJSONPath = "{.items[*]}"
					}
					registry := prometheus.NewRegistry()
					registry.MustRegister(collector)
					families, err := registry.Gather()
					if err != nil {
						t.Fatal(err)
					}
					if tc.value == "null" || tc.wantError {
						if len(families) != 0 {
							t.Fatalf("Expected no metrics for %s, got %v", tc.value, families)
						}
					} else {
						if len(families) != 1 || len(families[0].Metric) != 1 {
							t.Fatalf("Expected one metric, got %v", families)
						}
						got := families[0].Metric[0].GetGauge().GetValue()
						if got != tc.want && !(math.IsNaN(got) && math.IsNaN(tc.want)) {
							t.Fatalf("Got %v, want %v", got, tc.want)
						}
					}
					if tc.wantError {
						if !bytes.Contains(logs.Bytes(), []byte("Failed to convert extracted value to float64")) {
							t.Fatalf("Expected a conversion error, got %q", logs.String())
						}
					} else if logs.Len() != 0 {
						t.Fatalf("Unexpected logs: %s", logs.String())
					}
				})
			}
		}
	}
}
