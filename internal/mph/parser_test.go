package mph

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func createSyntheticSampleMph(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sample_model.mph")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create synthetic mph: %v", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	wVer, _ := zw.Create("fileversion")
	_, _ = wVer.Write([]byte("1979:COMSOL 6.3.0.290"))

	wLic, _ := zw.Create("usedlicenses.txt")
	_, _ = wLic.Write([]byte("COMSOL\nCFD\n"))

	wModel, _ := zw.Create("dmodel.xml")
	_, _ = wModel.Write([]byte(`
<model>
  <Study tag="std1" name="研究 1">
    <StudyFeature op="Stationary" tag="stat" name="稳态"/>
  </Study>
  <Study tag="std2" name="研究 2">
    <StudyFeature op="Transient" tag="time" name="瞬态"/>
  </Study>
</model>`))

	if err := zw.Close(); err != nil {
		t.Fatalf("close synthetic mph: %v", err)
	}
	return p
}

func TestParseSampleMph(t *testing.T) {
	sample := os.Getenv("CRR_SAMPLE_MPH")
	if sample == "" {
		sample = createSyntheticSampleMph(t)
	} else if _, err := os.Stat(sample); os.IsNotExist(err) {
		t.Skip("CRR_SAMPLE_MPH path not found")
	}

	meta, err := ParseFile(sample)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}

	if meta.ComsolVersion != "6.3.0.290" && meta.ComsolVersion == "" {
		t.Errorf("expected non-empty ComsolVersion")
	}
	if len(meta.Studies) < 2 {
		t.Fatalf("expected at least 2 studies in sample, got %d", len(meta.Studies))
	}
	if meta.Studies[0].Tag != "std1" {
		t.Errorf("expected first study tag std1, got %q", meta.Studies[0].Tag)
	}
	if meta.Studies[1].Tag != "std2" {
		t.Errorf("expected second study tag std2, got %q", meta.Studies[1].Tag)
	}
	if len(meta.Studies[0].Steps) == 0 || len(meta.Studies[1].Steps) == 0 {
		t.Errorf("expected non-empty steps in studies: %+v", meta.Studies)
	}
}

func TestCheckVersionCompatibility(t *testing.T) {
	cases := []struct {
		model, server, want string
	}{
		{"6.3.0.290", "6.3.0.290", "match"},
		{"6.3.0.250", "6.3.0.290", "compatible"},
		{"6.2.0.290", "6.3.0.290", "compatible"},
		{"6.4.0.100", "6.3.0.290", "incompatible"},
		{"", "6.3.0.290", "unknown"},
	}
	for _, tc := range cases {
		got := CheckVersionCompatibility(tc.model, tc.server)
		if got.Status != tc.want {
			t.Errorf("CheckVersionCompatibility(%q, %q) = %q, want %q", tc.model, tc.server, got.Status, tc.want)
		}
	}
}
