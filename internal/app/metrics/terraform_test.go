// Tests that deploy/terraform/datadog stays in step with the metric catalogue: core's and the platform's own.

package metrics

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
)

// terraform is every file of the Datadog stack, joined.
func terraform(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "deploy", "terraform", "datadog", "*.tf"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Terraform files: %v", err)
	}
	var b strings.Builder
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(src)
		b.WriteByte('\n')
	}
	return b.String()
}

// TestTerraformReadsWhatIsSent looks up every argus.* metric a widget or a monitor asks for.
func TestTerraformReadsWhatIsSent(t *testing.T) {
	query := regexp.MustCompile(`(?:^|[^\w.])(argus\.[a-z_]+(?:\.[a-z_0-9]+)*)\{`)
	used := query.FindAllStringSubmatch(terraform(t), -1)
	if len(used) == 0 {
		t.Fatal("no argus.* queries found")
	}
	for _, m := range used {
		if _, ok := telemetry.Metrics[m[1]]; !ok {
			t.Errorf("Terraform reads %s, which nothing sends", m[1])
		}
	}
}

// TestEveryMetricIsShown checks that each metric has a widget or a monitor.
func TestEveryMetricIsShown(t *testing.T) {
	tf := terraform(t)
	for _, name := range slices.Sorted(maps.Keys(telemetry.Metrics)) {
		if !strings.Contains(tf, name+"{") {
			t.Errorf("%s has no widget and no monitor", name)
		}
	}
}

// TestHistogramsHavePercentiles compares the percentile configuration with the histograms and their tags.
func TestHistogramsHavePercentiles(t *testing.T) {
	block := regexp.MustCompile(`(?s)distributions = \{(.*?)\n  \}`).FindStringSubmatch(terraform(t))
	if block == nil {
		t.Fatal("no distributions in Terraform")
	}
	quoted := regexp.MustCompile(`"(\w+)"`)
	configured := map[string][]string{}
	entry := regexp.MustCompile(`"(argus\.[a-z_.]+)"\s*=\s*\[([^\]]*)\]`)
	for _, m := range entry.FindAllStringSubmatch(block[1], -1) {
		tags := []string{}
		for _, q := range quoted.FindAllStringSubmatch(m[2], -1) {
			tags = append(tags, q[1])
		}
		configured[m[1]] = tags
	}
	want := map[string][]string{}
	for name, m := range telemetry.Metrics {
		if m.Kind == "histogram" {
			want[name] = m.Tags
		}
	}
	for name := range maps.Keys(configured) {
		if _, ok := want[name]; !ok {
			t.Errorf("%s has percentiles but is no histogram", name)
		}
	}
	for name, tags := range want {
		got, ok := configured[name]
		if !ok || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(tags))) {
			t.Errorf("%s: percentiles over %v, want %v", name, got, tags)
		}
	}
}
