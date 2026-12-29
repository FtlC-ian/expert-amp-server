// Command winversion derives Windows version-resource values from a release
// version string and emits a go-winres JSON document (or the numeric version).
//
// Rule: ProductVersion is the full release string exactly as supplied.
// FileVersion / the fixed numeric version is the semver core MAJOR.MINOR.PATCH
// plus ".0" taken from a "v?MAJOR.MINOR.PATCH" prefix (prerelease/build/git-
// describe suffixes ignored). Anything else (ci-<sha>, dev, ...) maps to 0.0.0.0.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
)

const (
	productName = "Expert Amp Server"
	company     = "Ian Ferrell"
	description = "Expert Amp Server"
	copyright   = "Copyright (c) Ian Ferrell"
	originalExe = "expert-amp-server.exe"
)

var semverCore = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:[-+].*)?$`)

// Numeric returns the four-part Windows version for a release string.
func Numeric(version string) string {
	m := semverCore.FindStringSubmatch(version)
	if m == nil {
		return "0.0.0.0"
	}
	for _, part := range m[1:4] {
		if n, err := strconv.ParseUint(part, 10, 64); err != nil || n > 65535 {
			return "0.0.0.0"
		}
	}
	return m[1] + "." + m[2] + "." + m[3] + ".0"
}

type document map[string]any

// Resource builds the go-winres document for the given release string.
func Resource(version string) document {
	numeric := Numeric(version)
	return document{"RT_VERSION": document{"#1": document{"0409": document{
		"fixed": document{"file_version": numeric, "product_version": numeric},
		"info": document{"0409": document{
			"CompanyName":      company,
			"FileDescription":  description,
			"FileVersion":      numeric,
			"LegalCopyright":   copyright,
			"OriginalFilename": originalExe,
			"ProductName":      productName,
			"ProductVersion":   version,
		}},
	}}}}
}

// Verify compares an extracted winres.json with the resource expected for version.
func Verify(path, version string) error {
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	want, err := json.Marshal(Resource(version))
	if err != nil {
		return err
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		return err
	}
	if err := json.Unmarshal(want, &w); err != nil {
		return err
	}
	if Numeric(version) == "0.0.0.0" {
		// go-winres omits an all-zero fixed block when extracting.
		omitZeroFixed(g)
		omitZeroFixed(w)
	}
	if !reflect.DeepEqual(g, w) {
		return fmt.Errorf("extracted resource differs from expected for %q:\n got: %s\nwant: %s", version, got, want)
	}
	return nil
}

func omitZeroFixed(doc any) {
	m, _ := doc.(map[string]any)
	for _, k := range []string{"RT_VERSION", "#1", "0409"} {
		m, _ = m[k].(map[string]any)
	}
	if reflect.DeepEqual(m["fixed"], map[string]any{"file_version": "0.0.0.0", "product_version": "0.0.0.0"}) {
		delete(m, "fixed")
	}
}

func main() {
	version := flag.String("version", "", "release version string (required)")
	numeric := flag.Bool("numeric", false, "print only the numeric version")
	verify := flag.String("verify", "", "path to a go-winres extract winres.json to compare against -version")
	flag.Parse()
	if *version == "" {
		fmt.Fprintln(os.Stderr, "winversion: -version is required")
		os.Exit(2)
	}
	if *numeric {
		fmt.Println(Numeric(*version))
		return
	}
	if *verify != "" {
		if err := Verify(*verify, *version); err != nil {
			fmt.Fprintln(os.Stderr, "winversion: verify failed:", err)
			os.Exit(1)
		}
		fmt.Println("version resource OK:", Numeric(*version), *version)
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(Resource(*version)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
