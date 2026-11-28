package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EfraHdz-git/owlid/internal/config"
)

func TestNotifySetupWhatsAppAndRemove(t *testing.T) {
	dir := shortHome(t)
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("  secret-token \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("notify", "setup", "whatsapp", "--phone-number-id", "123", "--token-file", tokenFile,
		"--to", "+52 1 55-1234-5678", "--template", "aviso", "--language", "es_MX", "--param", "Owlid", "--param", "{summary}")
	if code != ExitOK || !strings.Contains(out, "whatsapp configured") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out+errOut, "secret-token") {
		t.Fatal("token echoed to the terminal")
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := cfg.WhatsApp
	if w == nil || w.Token != "secret-token" || w.To[0] != "5215512345678" || w.Params[1] != "{summary}" {
		t.Fatalf("config: %+v", w)
	}

	if code, _, _ := run("notify", "setup", "ntfy"); code != ExitOK {
		t.Fatal("ntfy setup failed")
	}
	cfg, _ = config.Load(dir)
	if got := cfg.Notifiers(); len(got) != 2 {
		t.Fatalf("notifiers %v", got)
	}
	if code, _, _ := run("notify", "remove", "whatsapp"); code != ExitOK {
		t.Fatal("remove failed")
	}
	cfg, _ = config.Load(dir)
	if cfg.WhatsApp != nil || cfg.Ntfy == nil {
		t.Fatalf("after remove: %+v", cfg)
	}
}

func TestNotifySetupWhatsAppValidation(t *testing.T) {
	shortHome(t)
	cases := [][]string{
		{"notify", "setup", "whatsapp", "--phone-number-id", "1", "--to", "1", "--template", "x"},                          // no token
		{"notify", "setup", "whatsapp", "--token-file", "/nope", "--phone-number-id", "1", "--to", "1", "--template", "x"}, // unreadable
		{"notify", "test"}, // nothing configured yet
	}
	for _, args := range cases {
		if code, _, _ := run(args...); code == ExitOK {
			t.Errorf("%v: expected failure", args)
		}
	}
}
