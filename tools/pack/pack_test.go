package main

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/holdem/extension"
)

// fakePackage lays out Hold 'Em's package with stand-in backends and writes
// its inventory, as the build does.
func fakePackage(t *testing.T, edit func(m *sdk.Manifest)) string {
	t.Helper()
	root := t.TempDir()
	m := extension.Manifest()
	if edit != nil {
		edit(&m)
	}
	files := map[string]string{"LICENSE": "licence", "web/tables.html": "<p>tables</p>", "web/table.html": "<p>table</p>"}
	for _, p := range m.Backends {
		files[p] = "a stand-in for " + p
	}
	for p, text := range files {
		write(t, root, p, text)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, sdk.ManifestFile, string(data))
	if err := writeInventory(root); err != nil {
		t.Fatal(err)
	}
	return root
}

func write(t *testing.T, root, p, text string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestAPackageWithItsInventoryPassesTheCheck(t *testing.T) {
	root := fakePackage(t, nil)
	if err := check(root); err != nil {
		t.Fatal(err)
	}
	m, err := sdk.ReadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 6 || m.Signature != "" || m.Publisher.Key != "" {
		t.Fatalf("the inventory has %d files, and the signature %q and key %q should both be empty", len(m.Files), m.Signature, m.Publisher.Key)
	}
}

// TestTheCheckFailsAWrongManifestOrInventory makes each fault the build must
// catch and requires the check to name it.
func TestTheCheckFailsAWrongManifestOrInventory(t *testing.T) {
	cases := []struct {
		name  string
		fault func(t *testing.T, root string)
		want  string
	}{
		{"a file changed after the inventory", func(t *testing.T, root string) {
			write(t, root, "web/table.html", "<p>changed</p>")
		}, "hash for web/table.html"},
		{"a file the inventory does not list", func(t *testing.T, root string) {
			write(t, root, "web/extra.js", "extra")
		}, "does not list"},
		{"a listed file missing", func(t *testing.T, root string) {
			os.Remove(filepath.Join(root, "LICENSE"))
		}, "lists LICENSE"},
		{"a backend missing from package and inventory", func(t *testing.T, root string) {
			os.Remove(filepath.Join(root, "bin", "dinah-holdem"))
			if err := writeInventory(root); err != nil {
				t.Fatal(err)
			}
		}, "linux backend"},
		{"a page missing from package and inventory", func(t *testing.T, root string) {
			os.Remove(filepath.Join(root, "web", "tables.html"))
			if err := writeInventory(root); err != nil {
				t.Fatal(err)
			}
		}, "web/tables.html"},
		{"a manifest the SDK refuses", func(t *testing.T, root string) {
			raw, _ := os.ReadFile(filepath.Join(root, sdk.ManifestFile))
			write(t, root, sdk.ManifestFile, strings.Replace(string(raw), `"models.ask"`, `"everything"`, 1))
		}, "manifest is not valid"},
		{"a manifest with a field the SDK does not know", func(t *testing.T, root string) {
			raw, _ := os.ReadFile(filepath.Join(root, sdk.ManifestFile))
			write(t, root, sdk.ManifestFile, strings.Replace(string(raw), `"version"`, `"extra": 1, "version"`, 1))
		}, "manifest is not valid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := fakePackage(t, nil)
			c.fault(t, root)
			err := check(root)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("the check gave %v, which should mention %q", err, c.want)
			}
		})
	}
}

func TestTheCheckFailsABackendThatIsNotAProgramForItsSystem(t *testing.T) {
	root := fakePackage(t, nil)
	err := checkBackends(root)
	if err == nil || !strings.Contains(err.Error(), "is not a") {
		t.Fatalf("a stand-in backend passed as a program: %v", err)
	}
	if runtime.GOARCH != "amd64" {
		return
	}
	// The test's own program is an amd64 program for the system it runs on,
	// and for no other.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := executableFor(runtime.GOOS, self); err != nil {
		t.Fatalf("this test's own program failed as a %s backend: %v", runtime.GOOS, err)
	}
	other := "linux"
	if runtime.GOOS == "linux" {
		other = "windows"
	}
	if err := executableFor(other, self); err == nil {
		t.Fatalf("a %s program passed as a %s backend", runtime.GOOS, other)
	}
}

// inScratch makes the signed copy in a directory of the test's own, so the
// test can see whether a copy is left behind, and restores the signing and
// removal steps afterwards.
func inScratch(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	scratch = dir
	t.Cleanup(func() { scratch, signFiles, removeTree = "", sdk.Sign, os.RemoveAll })
	return dir
}

func leftBehind(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestTheSignedCopyIsGoneAfterTheCheck requires the signed copy to be
// removed whether the check passes or fails.
func TestTheSignedCopyIsGoneAfterTheCheck(t *testing.T) {
	root := fakePackage(t, nil)
	dir := inScratch(t)
	if err := check(root); err != nil {
		t.Fatal(err)
	}
	if left := leftBehind(t, dir); len(left) > 0 {
		t.Fatalf("a passing check left %v behind", left)
	}
	signFiles = func(string, ed25519.PrivateKey) (sdk.Manifest, error) {
		return sdk.Manifest{}, errors.New("an injected signing failure")
	}
	if err := check(root); err == nil || !strings.Contains(err.Error(), "an injected signing failure") {
		t.Fatalf("a failed signing gave %v", err)
	}
	if left := leftBehind(t, dir); len(left) > 0 {
		t.Fatalf("a failing check left %v behind", left)
	}
}

// TestACopyThatIsNotRemovedFailsTheCheck injects a failed removal, and a
// removal that reports success but leaves the copy, into a check that
// otherwise passes, and then into one that fails.
func TestACopyThatIsNotRemovedFailsTheCheck(t *testing.T) {
	root := fakePackage(t, nil)
	inScratch(t)
	removeTree = func(string) error { return errors.New("an injected removal failure") }
	if err := check(root); err == nil || !strings.Contains(err.Error(), "an injected removal failure") {
		t.Fatalf("a failed removal gave %v", err)
	}
	removeTree = func(string) error { return nil }
	if err := check(root); err == nil || !strings.Contains(err.Error(), "still on disk") {
		t.Fatalf("a copy left on disk gave %v", err)
	}
	// Both fail: the error reports both.
	removeTree = func(string) error { return errors.New("an injected removal failure") }
	signFiles = func(string, ed25519.PrivateKey) (sdk.Manifest, error) {
		return sdk.Manifest{}, errors.New("an injected signing failure")
	}
	err := check(root)
	if err == nil || !strings.Contains(err.Error(), "an injected signing failure") || !strings.Contains(err.Error(), "an injected removal failure") {
		t.Fatalf("a failed check and a failed removal gave %v", err)
	}
}
