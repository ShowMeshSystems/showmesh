package enrollment

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"
)

func TestGenerateCodeFormatAndNormalize(t *testing.T) {
	for i := 0; i < 200; i++ {
		code, err := GenerateCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != 9 || code[4] != '-' {
			t.Fatalf("code %q is not XXXX-XXXX", code)
		}
		if strings.ContainsAny(code, "ILOU") {
			t.Fatalf("code %q uses a letter Crockford base32 excludes", code)
		}
		want := code[:4] + code[5:]
		for _, variant := range []string{code, strings.ToLower(code), want, strings.ToLower(want), " " + code + " "} {
			got, ok := NormalizeCode(variant)
			if !ok || got != want {
				t.Fatalf("NormalizeCode(%q) = %q, %v; want %q", variant, got, ok, want)
			}
		}
	}
}

func TestNormalizeCodeRefusesMalformed(t *testing.T) {
	for _, bad := range []string{"", "ABCD-234", "ABCD-23456", "ABCD_2345", "ABCU-2345", "AB-CD2345", "ABCD--2345"} {
		if got, ok := NormalizeCode(bad); ok {
			t.Errorf("NormalizeCode(%q) = %q, accepted; want refused", bad, got)
		}
	}
	if got, ok := NormalizeCode("abco-il23"); !ok || got != "ABC01123" {
		t.Errorf("NormalizeCode applies Crockford substitutions: got %q, %v; want ABC01123", got, ok)
	}
}

func TestPasswdEntryVerifies(t *testing.T) {
	entry, err := passwdEntry("render-01", "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(entry, "render-01:$7$101$") {
		t.Fatalf("entry %q lacks the Mosquitto 2.0 $7$101$ prefix", entry)
	}
	parts := strings.Split(entry, "$")
	if len(parts[3]) != 16 || len(parts[4]) != 88 {
		t.Fatalf("salt/hash lengths = %d/%d, want 16/88 (12 and 64 bytes, padded base64)", len(parts[3]), len(parts[4]))
	}
	if !verifyPasswdEntry(entry, "render-01", "s3cret") || verifyPasswdEntry(entry, "render-01", "wrong") {
		t.Fatal("entry does not verify its own password, or verifies a wrong one")
	}
}

func TestUpsertPasswdEntryKeepsOtherLines(t *testing.T) {
	old := []byte("coordinator:$7$101$aaa$bbb\nrender-01:$7$101$old$old\nfpp:$7$101$ccc$ddd\n")
	got := upsertPasswdEntry(old, "render-01", "render-01:NEW")
	want := "coordinator:$7$101$aaa$bbb\nrender-01:NEW\nfpp:$7$101$ccc$ddd\n"
	if string(got) != want {
		t.Fatalf("replace: got %q, want %q", got, want)
	}
	got = upsertPasswdEntry(old, "audio-01", "audio-01:NEW")
	if string(got) != string(old)+"audio-01:NEW\n" {
		t.Fatalf("append: got %q", got)
	}
}

// scriptSandbox copies generate-credentials.sh and acl.conf into a fresh
// mosquitto directory beside an empty deploy directory, with the marker set.
func scriptSandbox(t *testing.T, passwd string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "mosquitto")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"generate-credentials.sh", "acl.conf"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "mosquitto", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, passwdFileName), []byte(passwd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, aclMigrationMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runRenderACL runs the real script's --render-acl with a PATH holding only
// the tools it needs, so it never reaches docker.
func runRenderACL(t *testing.T, dir string) error {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	bin := t.TempDir()
	for _, tool := range []string{"cat", "mktemp", "chmod", "mv", "rm", "dirname"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(bash, filepath.Join(dir, "generate-credentials.sh"), "--render-acl")
	cmd.Env = []string{"PATH=" + bin}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(string(out))
	}
	return nil
}

func TestRenderACLMatchesScriptByteForByte(t *testing.T) {
	passwd := "coordinator:$7$101$a$b\nfpp:$7$101$a$b\nhealthcheck:$7$101$a$b\nrender-01:$7$101$a$b\n" +
		"observer:$7$101$a$b\nintegration:$7$101$a$b\naudio-node-2:$7$101$a$b\n\nx9:$7$101$a$b\ntrailing-no-newline:$7$101$a$b"
	dir := scriptSandbox(t, passwd)
	if err := runRenderACL(t, dir); err != nil {
		t.Fatalf("script --render-acl failed: %v", err)
	}
	fromScript, err := os.ReadFile(filepath.Join(dir, aclGeneratedFileName))
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile(filepath.Join(dir, aclBaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	fromGo, err := renderACL(base, []byte(passwd), false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fromGo, fromScript) {
		t.Fatalf("Go ACL differs from the script's.\n--- script ---\n%s\n--- go ---\n%s", fromScript, fromGo)
	}
	if !bytes.Contains(fromGo, []byte("user render-01\n")) || bytes.Contains(fromGo, []byte("user trailing-no-newline")) {
		t.Fatal("fixture did not exercise the node block or the unterminated last line")
	}
	if bytes.Count(fromGo, []byte("user integration\n")) != 1 || !bytes.Contains(fromGo, []byte("topic readwrite showmesh-actions/#")) {
		t.Fatal("the integration login must keep only its fixed showmesh-actions/# grant, never an agent block")
	}
}

func TestRenderACLRefusesInvalidUsernameLikeScript(t *testing.T) {
	passwd := "coordinator:$7$101$a$b\nBad_User:$7$101$a$b\n"
	dir := scriptSandbox(t, passwd)
	if err := runRenderACL(t, dir); err == nil {
		t.Fatal("script accepted an invalid username; the fixture no longer tests the refusal")
	}
	if _, err := renderACL(nil, []byte(passwd), false); !errors.Is(err, ErrBrokerFilesUnavailable) {
		t.Fatalf("renderACL error = %v, want a refusal", err)
	}
}

func brokerDir(t *testing.T, passwd string, marker bool) string {
	t.Helper()
	dir := t.TempDir()
	base, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "mosquitto", aclBaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, aclBaseFileName), base, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, passwdFileName), []byte(passwd), 0o640); err != nil {
		t.Fatal(err)
	}
	if marker {
		if err := os.WriteFile(filepath.Join(dir, aclMigrationMarker), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestProvisionWritesBothFilesAndUndoRestoresThem(t *testing.T) {
	passwd := "coordinator:$7$101$a$b\nrender-01:$7$101$old$old\n"
	dir := brokerDir(t, passwd, true)
	b := NewBrokerFiles(dir)
	password, undo, err := b.Provision("render-01")
	if err != nil {
		t.Fatal(err)
	}
	gotPasswd, _ := os.ReadFile(filepath.Join(dir, passwdFileName))
	lines := strings.Split(strings.TrimSpace(string(gotPasswd)), "\n")
	if len(lines) != 2 || lines[0] != "coordinator:$7$101$a$b" || !verifyPasswdEntry(lines[1], "render-01", password) {
		t.Fatalf("passwd after provision = %q", gotPasswd)
	}
	acl, err := os.ReadFile(filepath.Join(dir, aclGeneratedFileName))
	if err != nil || !bytes.Contains(acl, []byte("user render-01\n")) {
		t.Fatalf("acl.generated.conf missing the node block: %v\n%s", err, acl)
	}
	if fi, _ := os.Stat(filepath.Join(dir, passwdFileName)); fi.Mode().Perm() != passwdFileMode {
		t.Errorf("passwd mode = %v, want %v", fi.Mode().Perm(), passwdFileMode)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(filepath.Join(dir, passwdFileName))
	if string(restored) != passwd {
		t.Fatalf("undo left passwd = %q, want %q", restored, passwd)
	}
	if _, err := os.Stat(filepath.Join(dir, aclGeneratedFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undo left an acl.generated.conf that did not exist before: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") || strings.HasPrefix(e.Name(), ".showmesh-write-check-") {
			t.Errorf("left a temporary file behind: %s", e.Name())
		}
	}
}

func TestCheckExplainsWhatToFix(t *testing.T) {
	cases := map[string]struct {
		b    *BrokerFiles
		want string
	}{
		"unset":      {NewBrokerFiles(""), "SHOWMESH_BROKER_CONFIG_DIR is not set"},
		"no marker":  {NewBrokerFiles(brokerDir(t, "coordinator:x\n", false)), "--migrate-existing"},
		"no passwd":  {NewBrokerFiles(t.TempDir()), "generate-credentials.sh"},
		"good state": {NewBrokerFiles(brokerDir(t, "coordinator:x\n", true)), ""},
	}
	for name, tc := range cases {
		err := tc.b.Check()
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: Check() = %v, want nil", name, err)
			}
			continue
		}
		if !errors.Is(err, ErrBrokerFilesUnavailable) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Check() = %v, want a refusal mentioning %q", name, err, tc.want)
		}
	}
}

func TestTrimFieldDropsNonPrintableAndCutsOnARuneBoundary(t *testing.T) {
	if got := trimField(" pi\x00-\x1b[31mnode\u200b\n "); got != "pi-[31mnode" {
		t.Fatalf("trimField kept a control or format character: %q", got)
	}
	if got := trimField("ok\xffname"); got != "okname" {
		t.Fatalf("trimField kept invalid UTF-8: %q", got)
	}
	long := strings.Repeat("a", 127) + "é" + "tail"
	got := trimField(long)
	if !utf8.ValidString(got) || len(got) > 128 || got != strings.Repeat("a", 127) {
		t.Fatalf("trimField(%d bytes) = %q (%d bytes), want 127 a's cut before the two-byte rune", len(long), got, len(got))
	}
}

func TestPasswordMatches(t *testing.T) {
	good, err := passwdEntry("integration", "right")
	if err != nil {
		t.Fatal(err)
	}
	other, err := passwdEntry("integration", "other")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		passwd string
		want   bool
	}{
		"same password":     {"coordinator:x\n" + good + "\n", true},
		"another password":  {other + "\n", false},
		"no login":          {"coordinator:x\n", false},
		"conflicting lines": {good + "\n" + other + "\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "passwd"), []byte(tc.passwd), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := NewBrokerFiles(dir).PasswordMatches("integration", "right"); err != nil || got != tc.want {
				t.Fatalf("PasswordMatches = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
	if _, err := NewBrokerFiles(t.TempDir()).PasswordMatches("integration", "right"); !errors.Is(err, ErrBrokerFilesUnavailable) {
		t.Fatalf("missing password file: err = %v", err)
	}
}

func TestIntegrationNodeKeepsItsTopicsUntilTheCoordinatorTakesTheLogin(t *testing.T) {
	const block = "topic write showmesh/nodes/integration/hello\n"
	const login = "integration:$7$101$a$b\n"
	for name, tc := range map[string]struct {
		passwd   string
		hadBlock bool
		want     bool
	}{
		"existing block, login present": {login, true, true},
		"existing block, login removed": {"", true, false},
		"no existing block":             {login, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := scriptSandbox(t, "coordinator:$7$101$a$b\n"+tc.passwd)
			base, err := os.ReadFile(filepath.Join(dir, aclBaseFileName))
			if err != nil {
				t.Fatal(err)
			}
			old, err := renderACL(base, []byte(login), tc.hadBlock)
			if err != nil {
				t.Fatal(err)
			}
			aclPath := filepath.Join(dir, aclGeneratedFileName)
			if err := os.WriteFile(aclPath, old, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := runRenderACL(t, dir); err != nil {
				t.Fatal(err)
			}
			script, _ := os.ReadFile(aclPath)
			if got := bytes.Contains(script, []byte(block)); got != tc.want {
				t.Fatalf("script kept the node block = %v, want %v", got, tc.want)
			}

			files := NewBrokerFiles(dir)
			if _, _, err := files.Provision("render-01"); err != nil {
				t.Fatal(err)
			}
			enrolled, _ := os.ReadFile(aclPath)
			if err := runRenderACL(t, dir); err != nil {
				t.Fatal(err)
			}
			script, _ = os.ReadFile(aclPath)
			if got := bytes.Contains(enrolled, []byte(block)); got != tc.want || !bytes.Equal(enrolled, script) {
				t.Fatalf("enrolling another node kept the block = %v, want %v, and must match the script", got, tc.want)
			}
			if _, err := files.Remove("render-01"); err != nil {
				t.Fatal(err)
			}
			if removed, _ := os.ReadFile(aclPath); bytes.Contains(removed, []byte(block)) != tc.want {
				t.Fatalf("deleting another node's account must leave the node block as it was, want kept = %v", tc.want)
			}

			if _, _, err := files.Provision("integration"); err != nil {
				t.Fatal(err)
			}
			if err := runRenderACL(t, dir); err != nil {
				t.Fatal(err)
			}
			if own, _ := os.ReadFile(aclPath); bytes.Contains(own, []byte(block)) {
				t.Fatal("the coordinator's own login kept the node's topics")
			}
		})
	}
}

func TestRemoveDropsOneLoginAndUndoRestoresIt(t *testing.T) {
	passwd := "coordinator:$7$101$a$b\nrender-01:$7$101$c$d\nrender-011:$7$101$e$f\n"
	dir := brokerDir(t, passwd, true)
	files := NewBrokerFiles(dir)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	undo, err := files.Remove("render-01")
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got, want := read("passwd"), "coordinator:$7$101$a$b\nrender-011:$7$101$e$f\n"; got != want {
		t.Errorf("passwd = %q, want %q", got, want)
	}
	acl := read("acl.generated.conf")
	if strings.Contains(acl, "user render-01\n") || !strings.Contains(acl, "user render-011\n") {
		t.Errorf("acl = %s", acl)
	}
	if err := undo(); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := read("passwd"); got != passwd {
		t.Errorf("passwd after undo = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "acl.generated.conf")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("generated acl after undo: %v, want it gone as before", err)
	}
	if _, err := files.Remove("coordinator"); err == nil {
		t.Error("Remove of a fixed role succeeded")
	}
}

func TestFailedRemoveSaysWhetherTheLoginIsGone(t *testing.T) {
	old := []byte("render-01:$7$101$c$d\n")
	cause, restore := errors.New("write failed"), errors.New("restore failed")
	for _, tc := range []struct {
		name, passwdNow string
		restore         error
		notRestored     bool
	}{
		{"restored", "", nil, false},
		{"restore failed, login gone", "", restore, true},
		{"restore failed, login still there", string(old), restore, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := NewBrokerFiles(brokerDir(t, tc.passwdNow, true))
			err := files.failedRemove("render-01", old, cause, tc.restore)
			if !errors.Is(err, cause) || errors.Is(err, ErrBrokerLoginNotRestored) != tc.notRestored {
				t.Fatalf("err = %v, want not-restored %v", err, tc.notRestored)
			}
		})
	}
}

func TestFailedFileWriteReadsTheSameEveryTime(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "passwd"), 0o755); err != nil {
		t.Fatal(err)
	}
	first := writeFileAtomic(dir, "passwd", []byte("x"), passwdFileMode)
	second := writeFileAtomic(dir, "passwd", []byte("x"), passwdFileMode)
	if first == nil || second == nil || first.Error() != second.Error() || strings.Contains(first.Error(), ".tmp-") {
		t.Fatalf("errors = %v and %v, want the same text with no temporary name", first, second)
	}
	full := withoutTempName(&fs.PathError{Op: "write", Path: "/config/.passwd.tmp-123", Err: syscall.ENOSPC})
	if !errors.Is(full, syscall.ENOSPC) || strings.Contains(full.Error(), ".tmp-") {
		t.Fatalf("full disk error = %v", full)
	}
}
