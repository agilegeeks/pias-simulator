package reports

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func mkzip(t *testing.T, members map[string][]byte, order []string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range order {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(members[n])
	}
	_ = w.Close()
	return b.Bytes()
}

func TestReadSingleMember(t *testing.T) {
	good := mkzip(t, map[string][]byte{"MF_1.xml": []byte("<a/>")}, []string{"MF_1.xml"})
	n, c, err := ReadSingleMember(good, 1<<20)
	if err != nil || n != "MF_1.xml" || string(c) != "<a/>" {
		t.Fatalf("%q %q %v", n, c, err)
	}
	bad := map[string][]string{
		"doua membre": {"a.xml", "b.xml"},
		"traversare":  {"../a.xml"},
		"director":    {"d/a.xml"},
		"extensie":    {"a.txt"},
		"absolut":     {"/a.xml"},
		"gol":         {},
	}
	for label, names := range bad {
		m := map[string][]byte{}
		for _, n := range names {
			m[n] = []byte("<a/>")
		}
		if _, _, err := ReadSingleMember(mkzip(t, m, names), 1<<20); err == nil {
			t.Errorf("%s: acceptat", label)
		}
	}
	nested := mkzip(t, map[string][]byte{"a.xml": good}, []string{"a.xml"})
	if _, _, err := ReadSingleMember(nested, 1<<20); err == nil {
		t.Error("arhiva imbricata acceptata")
	}
	big := mkzip(t, map[string][]byte{"a.xml": bytes.Repeat([]byte("A"), 5<<20)}, []string{"a.xml"})
	if _, _, err := ReadSingleMember(big, 1<<20); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limita de decompresie: %v", err)
	}
	if _, _, err := ReadSingleMember([]byte("nu este zip"), 1<<20); err == nil {
		t.Error("date invalide acceptate")
	}
}

func TestDecodeBase64Limits(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 1000))
	if b, err := DecodeBase64(enc, 2000); err != nil || len(b) != 1000 {
		t.Fatalf("%d %v", len(b), err)
	}
	if _, err := DecodeBase64(enc, 500); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limita: %v", err)
	}
	for _, bad := range []string{"%%%", "abc", ""} {
		if _, err := DecodeBase64(bad, 100); err == nil {
			t.Errorf("%q acceptat", bad)
		}
	}
	// spatiile albe/liniile noi uzuale in Base64 MIME sunt tolerate
	if _, err := DecodeBase64(strings.Join([]string{enc[:40], enc[40:]}, "\n"), 2000); err != nil {
		t.Errorf("linii noi: %v", err)
	}
}

func TestBuildZipIsDeterministic(t *testing.T) {
	a, _ := BuildZip("x.xml", []byte("<a/>"))
	b, _ := BuildZip("x.xml", []byte("<a/>"))
	if !bytes.Equal(a, b) {
		t.Fatal("ZIP nedeterminist: hash-ul de reemitere ar diferi")
	}
}
