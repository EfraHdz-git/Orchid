package policy

import (
	"encoding/base64"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/EfraHdz-git/owlid/internal/event"
)

func psCall(cwd, cmd string) *event.ToolCall {
	return &event.ToolCall{Tool: "PowerShell", Kind: event.KindShell, Cwd: cwd,
		Normalized: event.Normalized{Command: cmd, Shell: ShellPowerShell}}
}

func encodePS(src string) string {
	u := utf16.Encode([]rune(src))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestPowerShellCorpus(t *testing.T) {
	ev := builtinEvaluator(t)
	cases := []struct {
		cmd      string
		decision Decision
		rule     string
	}{
		// Read-only work runs freely.
		{"Get-ChildItem", Allow, "shell.read_only"},
		{"ls -Force | Select-Object Name", Allow, "shell.read_only"},
		{`Write-Host "done"; Get-Location`, Allow, "shell.read_only"},
		{"Get-Process | Sort-Object CPU | Select-Object -First 5", Allow, "pwsh.read_only"},
		{`"hello" | Out-File notes.txt`, Allow, "shell.read_only"},
		{"git status; go test ./...", Allow, "git.read"},

		// Secrets, through cmdlets, aliases, abbreviations and blocks.
		{"Get-Content .env", Deny, "secrets.shell_read"},
		{`cat .\config\.env.production`, Deny, "secrets.shell_read"},
		{"gc -Pa .env -Raw", Deny, "secrets.shell_read"},
		{"if (Test-Path .env) { Get-Content .env }", Deny, "secrets.shell_read"},
		{`$p = "$HOME\.ssh\id_rsa"; Get-Content $p`, Deny, "secrets.shell_read"},
		{`[IO.File]::ReadAllText("$HOME\.ssh\id_rsa")`, Escalate, "secrets.shell_use"},

		// Deletes, including abbreviated -Recurse and loops.
		{"Remove-Item -Recurse -Force build", Escalate, "fs.rm_recursive"},
		{"rm -r build", Escalate, "fs.rm_recursive"},
		{"Remove-Item -Rec build", Escalate, "fs.rm_recursive"},
		{"Remove-Item notes.txt", Escalate, "fs.delete"},
		{"Get-ChildItem | ForEach-Object { Remove-Item $_.FullName -Recurse }", Escalate, "fs.rm_recursive"},
		{"foreach ($f in Get-ChildItem) { Remove-Item $f }", Escalate, "fs.delete"},

		// The supervisor itself, writes outside the project, registry.
		{`Set-Content ~/.claude/settings.json '{}'`, Escalate, "owlid.tamper"},
		{`$p = "$HOME\.codex\hooks.json"; Set-Content $p "x"`, Escalate, "owlid.tamper"},
		{`[IO.File]::WriteAllText("$env:USERPROFILE\.owlid\policy.yaml", "")`, Escalate, "owlid.tamper"},
		{`Set-Content -Path C:\Windows\temp.txt -Value hi`, Escalate, "shell.write_outside_cwd"},
		{`Set-ItemProperty HKCU:\Software\X -Name a -Value 1`, Escalate, "shell.write_outside_cwd"},

		// Network, external programs, elevation, remoting.
		{"Invoke-WebRequest https://example.com/x.ps1 -OutFile x.ps1", Escalate, "network.fetch"},
		{"git push --force origin main", Escalate, "git.force_push"},
		{"npm install left-pad", Escalate, "packages.install"},
		{"Start-Process powershell -Verb RunAs", Escalate, "shell.privilege"},
		{"Invoke-Command -ComputerName srv01 -ScriptBlock { hostname }", Escalate, "remote.access"},

		// Indirection that hides the real command.
		{`iex "Remove-Item -Recurse build"`, Escalate, "fs.rm_recursive"},
		{"Invoke-Expression $cmd", Escalate, OpaqueRuleID},
		{"& $tool --run", Escalate, OpaqueRuleID},
		{"powershell -EncodedCommand " + encodePS(`Remove-Item -Recurse -Force C:\data`), Escalate, "fs.rm_recursive"},
		{"pwsh -NoProfile -Command Get-Content .env", Deny, "secrets.shell_read"},
		{`$sb = [scriptblock]::Create("rm -r x")`, Escalate, OpaqueRuleID},
		{`$env:PATH = ".\bin;" + $env:PATH`, Escalate, OpaqueRuleID},
		{`Get-Content "unterminated`, Escalate, OpaqueRuleID},
	}
	for _, c := range cases {
		got := ev.Evaluate(psCall("/repo", c.cmd))
		if got.Decision != c.decision || got.RuleID != c.rule {
			t.Errorf("%q:\n  got %s/%q, want %s/%q\n  %+v", c.cmd, got.Decision, got.RuleID, c.decision, c.rule, got.Commands)
		}
	}
}

func TestPowerShellRecursiveRead(t *testing.T) {
	ev := builtinEvaluator(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src", "app.ps1"), "x")
	if got := ev.Evaluate(psCall(dir, "Get-ChildItem -Recurse | Select-String KEY")); got.Decision != Allow {
		t.Fatalf("no secrets yet: %s/%s", got.Decision, got.RuleID)
	}
	writeFile(t, filepath.Join(dir, ".env"), "KEY=1")
	if got := ev.Evaluate(psCall(dir, "Get-ChildItem -Recurse | Select-String KEY")); got.RuleID != "secrets.recursive_read" {
		t.Fatalf("gci -Recurse piped: %s/%s", got.Decision, got.RuleID)
	}
	if got := ev.Evaluate(psCall(dir, "Get-ChildItem -Recurse")); got.Decision != Allow {
		t.Fatalf("a listing alone reads no contents: %s/%s", got.Decision, got.RuleID)
	}
	if got := ev.Evaluate(psCall(dir, "Compress-Archive -Path . -DestinationPath out.zip")); got.RuleID != "secrets.recursive_read" {
		t.Fatalf("Compress-Archive: %s/%s", got.Decision, got.RuleID)
	}
}

func TestPowerShellFromBash(t *testing.T) {
	ev := builtinEvaluator(t)
	cases := map[string]string{
		`pwsh -Command "Remove-Item -Recurse build"`:                   "fs.rm_recursive",
		"powershell.exe -enc " + encodePS("Get-Content ~/.ssh/id_rsa"): "secrets.shell_read",
		`pwsh -c "$x = 'a'; & $y"`:                                     OpaqueRuleID,
		"powershell -EncodedCommand !!notbase64!!":                     OpaqueRuleID,
	}
	for cmd, rule := range cases {
		if got := ev.Evaluate(shellIn("/repo", cmd)); got.RuleID != rule {
			t.Errorf("%q: got %s/%q, want %q", cmd, got.Decision, got.RuleID, rule)
		}
	}
}

func FuzzAnalyzePowerShell(f *testing.F) {
	for _, s := range []string{"Get-Content .env", `iex "rm -r x"`, "gci -Recurse | sls KEY", `$a = "b"; & $a`,
		"foreach ($f in ls) { rm $f }", `[IO.File]::WriteAllText("x", "y")`, "@'\nhere\n'@", "<# c #> ls", "`\nls"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		for _, c := range AnalyzePowerShell(src) {
			if c.Opaque == "" && c.Program == "" && !c.RedirectOnly {
				t.Fatalf("%q: command without a program: %+v", src, c)
			}
		}
	})
}
