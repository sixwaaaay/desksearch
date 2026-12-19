package httpapi

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Real browser against the embedded production build and isolated PostgreSQL.
// The deterministic provider avoids credentials, external calls and billing in CI.
func TestBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TEST") != "1" {
		t.Skip("set BROWSER_TEST=1 to run Playwright")
	}
	s, _, _, _ := setup(t)
	server := httptest.NewUnstartedServer(nil)
	s.Config.PublicURL = "http://" + server.Listener.Addr().String()
	server.Config.Handler = s.Handler()
	server.Start()
	defer server.Close()
	// Use a fixed command without a shell; npm's CLI JS runs cross-platform.
	cli, e := filepath.Abs("../../web/node_modules/@playwright/test/cli.js")
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command("node", cli, "test")
	cmd.Dir = "../../web"
	cmd.Env = append(os.Environ(), "E2E_BASE_URL="+server.URL)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("browser tests failed: %v\n%s", e, out)
	} else {
		t.Log(string(out))
	}
}
