package seo

import (
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/siteconfig"
)

func TestRenderHTMLIncludesLLMsAutodiscoveryAndLocalGEO(t *testing.T) {
	settings := siteconfig.Defaults()
	settings.Title = "GCG Studio"
	settings.SiteURL = "https://studio.example.com"
	settings.GEORegion = "BR-SP"
	settings.GEOPlacename = "São Paulo"
	settings.GEOLatitude = "-23.5505"
	settings.GEOLongitude = "-46.6333"

	out := string(RenderHTML(Params{
		Type: TypeHome,
		Site: settings,
	}))

	for _, want := range []string{
		`<link rel="alternate" type="text/markdown" title="GCG Studio — LLMs" href="https://studio.example.com/llms.txt">`,
		`<meta name="geo.region" content="BR-SP">`,
		`<meta name="geo.placename" content="São Paulo">`,
		`<meta name="geo.position" content="-23.5505;-46.6333">`,
		`<meta name="ICBM" content="-23.5505, -46.6333">`,
		`"@type":"LocalBusiness"`,
		`"@type":"GeoCoordinates"`,
		`"latitude":"-23.5505"`,
		`"longitude":"-46.6333"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("RenderHTML() missing %q:\n%s", want, out)
		}
	}
}
