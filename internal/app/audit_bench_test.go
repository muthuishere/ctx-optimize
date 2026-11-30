package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkHookPostTool measures one in-process post-tool hook call on a 600-line
// Bash result, audit off vs on (ADR 2026-11-30-audit-switch-store-cap). Run with:
//
//	go test ./internal/app -run xxx -bench HookPostTool -benchmem -count 5
func BenchmarkHookPostTool(b *testing.B) {
	for _, audit := range []string{"off", "on"} {
		b.Run("audit_"+audit, func(b *testing.B) {
			root := b.TempDir()
			os.Setenv("CTX_OPTIMIZE_STORE", root)
			cfg := map[string]string{"all": "on"}
			if audit == "on" {
				cfg["compress_audit"] = "on"
			}
			data, _ := json.Marshal(cfg)
			os.WriteFile(filepath.Join(root, "config.json"), data, 0o644)
			cwd := b.TempDir()
			payload := withCwd(switchPayload(cwd), cwd)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				hookPostTool(nil, io.Discard, strings.NewReader(payload))
			}
		})
	}
}
