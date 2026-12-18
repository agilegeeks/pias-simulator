package xmlx

import (
	"strings"
	"testing"
)

func TestParseRejectsDTDAndDeepAndNonUTF8(t *testing.T) {
	if _, err := ParseBytes([]byte(`<?xml version="1.0"?><!DOCTYPE a [<!ENTITY x SYSTEM "file:///etc/passwd">]><a>&x;</a>`), 64); err == nil {
		t.Fatal("DOCTYPE acceptat")
	}
	deep := strings.Repeat("<a>", 200) + strings.Repeat("</a>", 200)
	if _, err := ParseBytes([]byte(deep), 128); err == nil {
		t.Fatal("adancime peste limita acceptata")
	}
	if _, err := ParseBytes([]byte("<a>\xff\xfe</a>"), 64); err == nil {
		t.Fatal("UTF-8 invalid acceptat")
	}
	if _, err := ParseBytes([]byte(`<?xml-stylesheet href="x"?><a/>`), 64); err == nil {
		t.Fatal("instructiune de procesare acceptata")
	}
	n, err := ParseBytes([]byte(`<p:a xmlns:p="urn:x" k="v"><p:b/></p:a>`), 64)
	if err != nil || n.Local != "a" || n.Space != "urn:x" || n.A("k") != "v" || n.Child("urn:x", "b") == nil {
		t.Fatalf("parsare normala: %+v %v", n, err)
	}
}

func TestEscape(t *testing.T) {
	if EscapeText(`a<b>&"`) != "a&lt;b&gt;&amp;\"" && EscapeText(`a<b>&"`) != "a&lt;b&gt;&amp;&#34;" {
		t.Fatalf("EscapeText: %q", EscapeText(`a<b>&"`))
	}
	if strings.ContainsAny(EscapeAttr(`"<&`), `"<`) {
		t.Fatalf("EscapeAttr: %q", EscapeAttr(`"<&`))
	}
}
