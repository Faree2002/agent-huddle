// Package winres holds the Windows resource sources (huddle.rc, huddle.manifest). They are compiled
// into cmd/huddle/rsrc_windows_amd64.syso by scripts/gen-winres.sh; this test only checks the sources.
package winres

import (
	"encoding/xml"
	"os"
	"regexp"
	"strings"
	"testing"
)

type manifest struct {
	Dependency []struct {
		Assembly struct {
			Identity struct {
				Name    string `xml:"name,attr"`
				Version string `xml:"version,attr"`
			} `xml:"assemblyIdentity"`
		} `xml:"dependentAssembly"`
	} `xml:"dependency"`
	Settings struct {
		DPIAware     string `xml:"windowsSettings>dpiAware"`
		DPIAwareness string `xml:"windowsSettings>dpiAwareness"`
	} `xml:"application"`
	Trust struct {
		Level struct {
			Level string `xml:"level,attr"`
		} `xml:"security>requestedPrivileges>requestedExecutionLevel"`
	} `xml:"trustInfo"`
}

func TestManifestDeclaresPerMonitorV2AndCommonControls(t *testing.T) {
	b, err := os.ReadFile("huddle.manifest")
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatalf("manifest is not valid XML: %v", err)
	}
	if !strings.HasPrefix(m.Settings.DPIAwareness, "PerMonitorV2") {
		t.Errorf("dpiAwareness = %q, want PerMonitorV2 first", m.Settings.DPIAwareness)
	}
	if m.Settings.DPIAware != "true/pm" {
		t.Errorf("dpiAware = %q, want true/pm (fallback for older Windows 10)", m.Settings.DPIAware)
	}
	cc := false
	for _, d := range m.Dependency {
		if d.Assembly.Identity.Name == "Microsoft.Windows.Common-Controls" && d.Assembly.Identity.Version == "6.0.0.0" {
			cc = true
		}
	}
	if !cc {
		t.Error("missing dependency on Microsoft.Windows.Common-Controls 6.0.0.0")
	}
	if m.Trust.Level.Level != "asInvoker" {
		t.Errorf("requestedExecutionLevel = %q, want asInvoker (no elevation prompt)", m.Trust.Level.Level)
	}
}

func TestRCEmbedsManifest(t *testing.T) {
	b, err := os.ReadFile("huddle.rc")
	if err != nil {
		t.Fatal(err)
	}
	// 1 = CREATEPROCESS_MANIFEST_RESOURCE_ID, 24 = RT_MANIFEST.
	if !regexp.MustCompile(`(?m)^1\s+24\s+"[^"]*huddle\.manifest"`).Match(b) {
		t.Error(`huddle.rc does not embed the manifest (expected: 1 24 "…huddle.manifest")`)
	}
}
