// Command pack prepares and checks a game extension's package directory,
// which tools/build.ps1 fills with the backends, the pages and the manifest.
//
//	pack inventory DIR   writes the package's file inventory into its manifest
//	pack check DIR       checks the package as the extension SDK will
//
// Neither command signs the package. The publisher's key is never read here.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	sdk "github.com/paulmooreparks/dinah-extension-go"
)

func main() {
	if len(os.Args) != 3 || (os.Args[1] != "inventory" && os.Args[1] != "check") {
		fmt.Fprintln(os.Stderr, "usage: pack inventory DIR | pack check DIR")
		os.Exit(2)
	}
	var err error
	if os.Args[1] == "inventory" {
		err = writeInventory(os.Args[2])
	} else {
		err = check(os.Args[2])
		if err == nil {
			err = checkBackends(os.Args[2])
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", os.Args[2], err)
		os.Exit(1)
	}
}

// writeInventory reads and validates the package's manifest, then writes it
// back with the inventory the SDK computes for the files beside it.
func writeInventory(root string) error {
	m, err := sdk.ReadManifest(root)
	if err != nil {
		return fmt.Errorf("the manifest is not valid: %w", err)
	}
	if m.Files, err = sdk.Inventory(root); err != nil {
		return fmt.Errorf("taking the inventory: %w", err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, sdk.ManifestFile), append(data, '\n'), 0644)
}

// check checks a package that has not been signed yet. The manifest must pass
// the SDK's validation, and its inventory must match the files in the package
// path for path and hash for hash, with every backend and page among them.
// Then a copy of the package is signed with a key made for this check alone,
// held in memory and thrown away, and the copy must pass the SDK's Verify,
// the check Dinah makes when it installs a package. A package that passes is
// one that signing with the publisher's key will not change except to add
// the publisher's key and the signature.
func check(root string) error {
	m, err := sdk.ReadManifest(root)
	if err != nil {
		return fmt.Errorf("the manifest is not valid: %w", err)
	}
	actual, err := sdk.Inventory(root)
	if err != nil {
		return fmt.Errorf("taking the inventory: %w", err)
	}
	if err := compare(m.Files, actual); err != nil {
		return err
	}
	for _, goos := range sortedKeys(m.Backends) {
		if _, ok := actual[m.Backends[goos]]; !ok {
			return fmt.Errorf("the %s backend %s is not in the package", goos, m.Backends[goos])
		}
	}
	for _, v := range m.Views {
		if _, ok := actual[v.Page]; !ok {
			return fmt.Errorf("the page %s of the view %s is not in the package", v.Page, v.ID)
		}
	}
	return trialSign(root, m)
}

// compare reports the first difference between the manifest's inventory and
// the files in the package.
func compare(listed, actual map[string]string) error {
	for _, p := range sortedKeys(listed) {
		hash, ok := actual[p]
		switch {
		case !ok:
			return fmt.Errorf("the inventory lists %s, which is not in the package", p)
		case hash != listed[p]:
			return fmt.Errorf("the inventory's hash for %s does not match the file", p)
		}
	}
	for _, p := range sortedKeys(actual) {
		if _, ok := listed[p]; !ok {
			return fmt.Errorf("the package holds %s, which the inventory does not list", p)
		}
	}
	return nil
}

// trialSign signs a copy of the package with a key made for the purpose and
// verifies the copy with the SDK. Removing the copy is part of the result:
// the check fails unless the copy is gone afterwards, and when both the
// check and the removal fail, the error reports both.
func trialSign(root string, m sdk.Manifest) error {
	tmp, err := os.MkdirTemp(scratch, "dinah-games-check-")
	if err != nil {
		return err
	}
	err = signCopy(root, tmp, m)
	return errors.Join(err, removeCopy(tmp))
}

// scratch is the directory the signed copy is made in, or empty for the
// system's temporary directory. signFiles and removeTree sign and remove
// the copy. A test replaces them to make either step fail.
var (
	scratch    = ""
	signFiles  = sdk.Sign
	removeTree = os.RemoveAll
)

// removeCopy removes the signed copy and confirms that it is gone.
func removeCopy(tmp string) error {
	if err := removeTree(tmp); err != nil {
		return fmt.Errorf("removing the signed copy at %s: %w", tmp, err)
	}
	switch _, err := os.Lstat(tmp); {
	case err == nil:
		return fmt.Errorf("the signed copy at %s is still on disk after its removal", tmp)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("confirming the signed copy at %s is gone: %w", tmp, err)
	}
	return nil
}

// signCopy copies the package into tmp, signs the copy with a key made for
// the purpose, and verifies it.
func signCopy(root, tmp string, m sdk.Manifest) error {
	names := append([]string{sdk.ManifestFile}, sortedKeys(m.Files)...)
	for _, p := range names {
		if err := copyFile(filepath.Join(root, filepath.FromSlash(p)), filepath.Join(tmp, filepath.FromSlash(p))); err != nil {
			return err
		}
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	signed, err := signFiles(tmp, key)
	if err != nil {
		return fmt.Errorf("signing a copy of the package: %w", err)
	}
	if _, err := sdk.Verify(tmp); err != nil {
		return fmt.Errorf("verifying a signed copy of the package: %w", err)
	}
	if err := compare(m.Files, signed.Files); err != nil {
		return fmt.Errorf("signing would change the inventory: %w", err)
	}
	return nil
}

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// checkBackends checks that each backend is an amd64 program for the
// operating system the manifest gives it, read with Go's own readers for the
// three executable formats.
func checkBackends(root string) error {
	m, err := sdk.ReadManifest(root)
	if err != nil {
		return fmt.Errorf("the manifest is not valid: %w", err)
	}
	for _, goos := range sortedKeys(m.Backends) {
		p := filepath.Join(root, filepath.FromSlash(m.Backends[goos]))
		if err := executableFor(goos, p); err != nil {
			return fmt.Errorf("the %s backend %s: %w", goos, m.Backends[goos], err)
		}
	}
	return nil
}

var errNotAmd64 = errors.New("it is not built for amd64")

func executableFor(goos, path string) error {
	switch goos {
	case "windows":
		f, err := pe.Open(path)
		if err != nil {
			return fmt.Errorf("it is not a Windows program: %w", err)
		}
		defer f.Close()
		if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
			return errNotAmd64
		}
	case "linux":
		f, err := elf.Open(path)
		if err != nil {
			return fmt.Errorf("it is not a Linux program: %w", err)
		}
		defer f.Close()
		if f.Machine != elf.EM_X86_64 {
			return errNotAmd64
		}
	case "darwin":
		f, err := macho.Open(path)
		if err != nil {
			return fmt.Errorf("it is not a macOS program: %w", err)
		}
		defer f.Close()
		if f.Cpu != macho.CpuAmd64 {
			return errNotAmd64
		}
	default:
		return fmt.Errorf("the operating system %q is not one the SDK accepts", goos)
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
