package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateSVGBlocksBypassVectors(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"svg-data-uri.svg":     `<svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/svg+xml;base64,PHN2Zz48c2NyaXB0PmFsZXJ0KDEpPC9zY3JpcHQ+PC9zdmc+"/></svg>`,
		"control-char-js.svg":  `<svg xmlns="http://www.w3.org/2000/svg"><a href="java&#x09;script:alert(1)"><rect width="10" height="10"/></a></svg>`,
		"smil-animate.svg":     `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"><animate attributeName="x" from="0" to="10"/></rect></svg>`,
		"smil-set.svg":         `<svg xmlns="http://www.w3.org/2000/svg"><set attributeName="href" to="javascript:alert(1)"/></svg>`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := validateSVG(p); err == nil {
			t.Errorf("validateSVG(%s) expected error, got nil", name)
		}
	}

	validPath := filepath.Join(dir, "clean.svg")
	validSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#0f172a"/></svg>`
	if err := os.WriteFile(validPath, []byte(validSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateSVG(validPath); err != nil {
		t.Errorf("validateSVG(clean.svg) unexpected error: %v", err)
	}
}
