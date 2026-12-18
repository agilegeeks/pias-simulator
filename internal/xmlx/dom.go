// Package xmlx provides hardened XML parsing (no DTD, no external resources, bounded
// depth) into a small DOM, plus libxml2-backed XML Schema 1.0 validation (schema.go).
package xmlx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	ErrDTD       = errors.New("DTD si declaratii de entitati sunt interzise")
	ErrProcInst  = errors.New("instructiuni de procesare interzise")
	ErrTooDeep   = errors.New("document XML prea adanc")
	ErrMalformed = errors.New("XML incorect format")
	ErrEmpty     = errors.New("document XML gol")
	ErrNotUTF8   = errors.New("codificare nesuportata (doar UTF-8)")
)

type Attr struct {
	Space, Local, Value string
}

// Node is an element with resolved namespaces. Text concatenates direct character data.
type Node struct {
	Space, Local string
	Attrs        []Attr
	Children     []*Node
	Text         string
	NS           map[string]string // prefix -> URI in scope (for QName values)
	Parent       *Node
	HasMixed     bool // true when non-whitespace text sits next to child elements
}

func (n *Node) Attr(local string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Space == "" && a.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

func (n *Node) AttrNS(space, local string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Space == space && a.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

func (n *Node) A(local string) string { v, _ := n.Attr(local); return v }

// Child returns the first child element with the given namespace and local name.
func (n *Node) Child(space, local string) *Node {
	for _, c := range n.Children {
		if c.Space == space && c.Local == local {
			return c
		}
	}
	return nil
}

func (n *Node) ChildrenNamed(space, local string) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Space == space && c.Local == local {
			out = append(out, c)
		}
	}
	return out
}

// Path returns a redacted structural path (element names only, no values).
func (n *Node) Path() string {
	var parts []string
	for c := n; c != nil; c = c.Parent {
		parts = append([]string{c.Local}, parts...)
	}
	return "/" + strings.Join(parts, "/")
}

// ResolveQName resolves prefix:local in the scope of the node.
func (n *Node) ResolveQName(v string) (space, local string) {
	prefix, loc, found := strings.Cut(v, ":")
	if !found {
		return n.NS[""], v
	}
	return n.NS[prefix], loc
}

// Parse reads a well-formed UTF-8 document with a single root. It rejects DTDs,
// processing instructions (other than the XML declaration) and documents deeper
// than maxDepth. It never touches the network or the filesystem.
func Parse(r io.Reader, maxDepth int) (*Node, error) {
	dec := xml.NewDecoder(r)
	dec.Strict = true
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		l := strings.ToLower(label)
		if l == "utf-8" || l == "utf8" {
			return in, nil
		}
		return nil, ErrNotUTF8
	}
	var root, cur *Node
	depth := 0
	scope := map[string]string{"xml": "http://www.w3.org/XML/1998/namespace"}
	var scopeStack []map[string]string
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, ErrNotUTF8) {
				return nil, ErrNotUTF8
			}
			return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, ErrDTD
		case xml.ProcInst:
			if t.Target != "xml" {
				return nil, ErrProcInst
			}
		case xml.StartElement:
			depth++
			if depth > maxDepth {
				return nil, ErrTooDeep
			}
			newScope := scope
			copied := false
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					if !copied {
						newScope = cloneScope(scope)
						copied = true
					}
					newScope[a.Name.Local] = a.Value
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					if !copied {
						newScope = cloneScope(scope)
						copied = true
					}
					newScope[""] = a.Value
				}
			}
			scopeStack = append(scopeStack, scope)
			scope = newScope
			n := &Node{Local: t.Name.Local, NS: scope, Parent: cur}
			if t.Name.Space == "" {
				n.Space = scope[""]
			} else if uri, ok := scope[t.Name.Space]; ok {
				n.Space = uri
			} else {
				return nil, fmt.Errorf("%w: prefixul %q nu este declarat", ErrMalformed, t.Name.Space)
			}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					continue
				}
				as := ""
				if a.Name.Space != "" {
					uri, ok := scope[a.Name.Space]
					if !ok {
						return nil, fmt.Errorf("%w: prefixul %q nu este declarat", ErrMalformed, a.Name.Space)
					}
					as = uri
				}
				n.Attrs = append(n.Attrs, Attr{Space: as, Local: a.Name.Local, Value: a.Value})
			}
			if cur == nil {
				if root != nil {
					return nil, fmt.Errorf("%w: mai multe elemente radacina", ErrMalformed)
				}
				root = n
			} else {
				cur.Children = append(cur.Children, n)
			}
			cur = n
		case xml.EndElement:
			depth--
			if cur != nil {
				cur = cur.Parent
			}
			scope = scopeStack[len(scopeStack)-1]
			scopeStack = scopeStack[:len(scopeStack)-1]
		case xml.CharData:
			if cur != nil {
				cur.Text += string(t)
			} else if len(bytes.TrimSpace(t)) > 0 {
				return nil, fmt.Errorf("%w: text in afara radacinii", ErrMalformed)
			}
		}
	}
	if root == nil {
		return nil, ErrEmpty
	}
	markMixed(root)
	return root, nil
}

func markMixed(n *Node) {
	if len(n.Children) > 0 && strings.TrimSpace(n.Text) != "" {
		n.HasMixed = true
	}
	for _, c := range n.Children {
		markMixed(c)
	}
}

func cloneScope(m map[string]string) map[string]string {
	c := make(map[string]string, len(m)+2)
	for k, v := range m {
		c[k] = v
	}
	return c
}

// ParseBytes is Parse over a byte slice.
func ParseBytes(b []byte, maxDepth int) (*Node, error) {
	return Parse(bytes.NewReader(b), maxDepth)
}

// EscapeText escapes character data for inclusion in XML text (once).
func EscapeText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// EscapeAttr escapes an attribute value (double-quoted).
func EscapeAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#10;", "\r", "&#13;", "\t", "&#9;")
	return r.Replace(s)
}
