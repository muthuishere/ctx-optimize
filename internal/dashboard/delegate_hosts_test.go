package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
)

func TestDelegateHostsDashboardAPIAndBedrockConfig(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "store")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	claude := &delegatehost.ClaudeAdapter{
		ClaudeDir: filepath.Join(tmp, ".claude"),
		StateDir:  root,
	}
	devin := &delegatehost.DevinAdapter{
		DevinConfigDir: filepath.Join(tmp, "devin"),
		StateDir:       root,
		SkipCLIDiscov:  true,
	}
	_ = os.MkdirAll(claude.ClaudeDir, 0o755)
	_ = os.MkdirAll(devin.DevinConfigDir, 0o755)
	_ = os.WriteFile(filepath.Join(claude.ClaudeDir, "settings.json"), []byte(`{"model":"opus"}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(devin.DevinConfigDir, "config.json"), []byte(`{"agent":{"model":"swe-2-1-medium"}}`+"\n"), 0o600)

	srv := httptest.NewServer(NewHandler(root, &Ops{
		DelegateRegistry: func() (*delegatehost.Registry, error) {
			return delegatehost.NewRegistry(claude, devin), nil
		},
	}))
	defer srv.Close()

	// 1. Fetch CSRF token + GET /api/delegate-hosts
	var tok struct{ Token string }
	_ = json.Unmarshal(get(t, srv.URL+"/api/token", 200), &tok)

	var listResp struct {
		Hosts             []delegateHostView `json:"hosts"`
		ProviderTemplates []ProviderTemplate `json:"provider_templates"`
	}
	_ = json.Unmarshal(get(t, srv.URL+"/api/delegate-hosts", 200), &listResp)
	if len(listResp.Hosts) != 2 || len(listResp.ProviderTemplates) < 3 {
		t.Fatalf("expected 2 hosts and >=3 provider templates, got hosts=%d templates=%d", len(listResp.Hosts), len(listResp.ProviderTemplates))
	}

	// 2. PUT without CSRF token MUST fail 403
	resp, _ := send(t, http.MethodPut, srv.URL+"/api/delegate-hosts", "", `{"host":"claude"}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without token, got %d", resp.StatusCode)
	}

	// 3. PUT with AWS Bedrock ProviderEnv + CustomModels
	cfg := claude.DefaultConfig()
	cfg.ProviderEnv = map[string]string{
		"CLAUDE_CODE_USE_BEDROCK":        "1",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "us.anthropic.claude-sonnet-4-6-v1:0",
	}
	cfg.CustomModels = []delegatehost.ModelOption{
		{ID: "us.anthropic.claude-sonnet-4-6-v1:0", Kind: "exact", Source: "aws-bedrock"},
	}
	payload, _ := json.Marshal(map[string]any{"host": "claude", "config": cfg})
	resp, body := send(t, http.MethodPut, srv.URL+"/api/delegate-hosts", tok.Token, string(payload))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"restart_required":true`) {
		t.Fatalf("PUT bedrock failed: status=%d body=%s", resp.StatusCode, string(body))
	}

	// 4. DELETE cleanly removes it
	resp, body = send(t, http.MethodDelete, srv.URL+"/api/delegate-hosts", tok.Token, `{"host":"claude"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"changed":true`) {
		t.Fatalf("DELETE failed: status=%d body=%s", resp.StatusCode, string(body))
	}
}
