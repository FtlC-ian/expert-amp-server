package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestNumeric(t *testing.T) {
	cases := map[string]string{
		"v0.5.3":                  "0.5.3.0",
		"0.5.3":                   "0.5.3.0",
		"v0.5.3-rc.1":             "0.5.3.0",
		"v1.2.3+build.7":          "1.2.3.0",
		"v0.5.2-3-gabc1234-dirty": "0.5.2.0",
		"v10.20.65535":            "10.20.65535.0",
		"v1.2.65536":              "0.0.0.0",
		"ci-1a2b3c4d":             "0.0.0.0",
		"ci-12345678":             "0.0.0.0",
		"dev":                     "0.0.0.0",
		"abc1234":                 "0.0.0.0",
		"v1.2":                    "0.0.0.0",
		"v01.2.3":                 "0.0.0.0",
		"v1.2.3x":                 "0.0.0.0",
		"":                        "0.0.0.0",
	}
	for in, want := range cases {
		if got := Numeric(in); got != want {
			t.Errorf("Numeric(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResourceMetadata(t *testing.T) {
	raw, err := json.Marshal(Resource("v0.5.3-rc.1"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		V struct {
			One struct {
				Z struct {
					Fixed map[string]string `json:"fixed"`
					Info  map[string]map[string]string
				} `json:"0409"`
			} `json:"#1"`
		} `json:"RT_VERSION"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	z := doc.V.One.Z
	if z.Fixed["file_version"] != "0.5.3.0" || z.Fixed["product_version"] != "0.5.3.0" {
		t.Fatalf("fixed = %v", z.Fixed)
	}
	info := z.Info["0409"]
	want := map[string]string{
		"ProductName": "Expert Amp Server", "CompanyName": "Ian Ferrell",
		"FileDescription": "Expert Amp Server", "FileVersion": "0.5.3.0",
		"ProductVersion": "v0.5.3-rc.1", "OriginalFilename": "expert-amp-server.exe",
	}
	for k, v := range want {
		if info[k] != v {
			t.Errorf("%s = %q, want %q", k, info[k], v)
		}
	}
}

func TestVerify(t *testing.T) {
	dir := t.TempDir()
	write := func(v string) string {
		raw, _ := json.Marshal(Resource(v))
		p := dir + "/" + v + ".json"
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := Verify(write("v1.2.3"), "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	if err := Verify(write("v1.2.3"), "v1.2.4"); err == nil {
		t.Fatal("expected mismatch for different version")
	}
}

func TestVerifyZeroFixedOmitted(t *testing.T) {
	// go-winres drops an all-zero fixed block on extract.
	doc := Resource("ci-abc")
	delete(doc["RT_VERSION"].(document)["#1"].(document)["0409"].(document), "fixed")
	raw, _ := json.Marshal(doc)
	p := t.TempDir() + "/w.json"
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(p, "ci-abc"); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyZeroVersionRejectsNonzeroFixedMetadata(t *testing.T) {
	for _, field := range []string{"file_version", "product_version"} {
		t.Run(field, func(t *testing.T) {
			doc := Resource("ci-abc")
			fixed := doc["RT_VERSION"].(document)["#1"].(document)["0409"].(document)["fixed"].(document)
			fixed[field] = "9.9.9.9"
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			p := t.TempDir() + "/w.json"
			if err := os.WriteFile(p, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err := Verify(p, "ci-abc"); err == nil {
				t.Fatal("accepted incorrect fixed " + field)
			}
		})
	}
}
