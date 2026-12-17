package update

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// GitHub stands in with release `tag`.
func github(t *testing.T, tag string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"` + tag + `","published_at":"2026-12-01T00:00:00Z"}`))
	}))
	t.Cleanup(srv.Close)
	old := releasesAPI
	releasesAPI = srv.URL
	t.Cleanup(func() { releasesAPI = old })
}

func devManifest(tag string) string {
	return `{"hold":[],"latest":null,"dev":{"tag":"` + tag + `","publishedAt":"2026-12-17T00:00:00Z","notes":["Test"],
		"files":{"` + assetName() + `":{"url":"https://glow.moe/api/live/download/` + tag + `/` + assetName() + `","sha256":"` + strings.Repeat("e", 64) + `"}}}}`
}

func TestATestBuildTakesANewerTestBuild(t *testing.T) {
	github(t, "v26.12")
	serve(t, devManifest("v27.1.DEV2"))
	tag, _, available := Check("v27.1.DEV1")
	if tag != "v27.1.DEV2" || !available {
		t.Fatalf("Check = %q %v", tag, available)
	}
	if got := assetURL("v27.1.DEV2"); !strings.HasPrefix(got, "https://glow.moe/") {
		t.Fatalf("assetURL = %q", got)
	}
}

func TestAReleaseBuildNeverSeesTheTestChannel(t *testing.T) {
	github(t, "v26.12")
	serve(t, devManifest("v27.1.DEV2"))
	tag, _, available := Check("v26.12")
	if tag != "v26.12" || available {
		t.Fatalf("Check = %q %v", tag, available)
	}
}

func TestATestBuildTakesTheRealRelease(t *testing.T) {
	github(t, "v27.1")
	serve(t, devManifest("v27.1.DEV2"))
	tag, _, available := Check("v27.1.DEV2")
	if tag != "v27.1" || !available {
		t.Fatalf("Check = %q %v", tag, available)
	}
}

func TestTheSameTestBuildIsNoUpdate(t *testing.T) {
	github(t, "v26.12")
	serve(t, devManifest("v27.1.DEV1"))
	if _, _, available := Check("v27.1.DEV1"); available {
		t.Fatal("offered the build it runs")
	}
}

func TestAReleaseTagInTheTestChannelIsIgnored(t *testing.T) {
	github(t, "v26.12")
	serve(t, devManifest("v27.1"))
	if tag, _, available := Check("v27.1.DEV1"); available || tag == "v27.1" {
		t.Fatalf("Check = %q %v", tag, available)
	}
}
