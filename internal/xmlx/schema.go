package xmlx

/*
#cgo pkg-config: libxml-2.0
#include <libxml/xmlversion.h>
#include <libxml/parser.h>
#include <libxml/xmlschemas.h>
#include <libxml/xmlerror.h>
#include <libxml/xmlIO.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>

// Resource control: libxml2 may only load files located under the allowed directory.
// Everything else (http://, ftp://, other paths) is refused, so a schema can never
// pull in a remote resource and an instance can never reach the network.
static char pias_allowed_dir[4096];
static xmlExternalEntityLoader pias_default_loader;

static xmlParserInputPtr pias_loader(const char *URL, const char *ID, xmlParserCtxtPtr ctxt) {
	if (URL == NULL) return NULL;
	size_t n = strlen(pias_allowed_dir);
	if (n == 0 || strncmp(URL, pias_allowed_dir, n) != 0) return NULL;
	if (strstr(URL, "..") != NULL) return NULL;
	return pias_default_loader(URL, ID, ctxt);
}

static void pias_init(const char *dir) {
	xmlInitParser();
	strncpy(pias_allowed_dir, dir, sizeof(pias_allowed_dir) - 1);
	pias_default_loader = xmlGetExternalEntityLoader();
	xmlSetExternalEntityLoader(pias_loader);
}

typedef struct {
	char buf[4096];
	size_t len;
	int count;
} pias_errbuf;

static void pias_append(pias_errbuf *eb, const char *fmt, int line, const char *msg) {
	if (eb->count >= 6) return;
	size_t room = sizeof(eb->buf) - eb->len;
	if (room < 2) return;
	int n = snprintf(eb->buf + eb->len, room, fmt, line, msg);
	if (n > 0) eb->len += ((size_t)n < room ? (size_t)n : room - 1);
	eb->count++;
}

static void pias_struct_err(void *ctx, xmlErrorPtr err) {
	pias_errbuf *eb = (pias_errbuf *)ctx;
	if (err == NULL) return;
	pias_append(eb, "linia %d: %s", err->line, err->message ? err->message : "eroare");
}

static xmlSchemaPtr pias_compile(const char *path, char *errout, size_t errcap) {
	pias_errbuf eb;
	memset(&eb, 0, sizeof(eb));
	xmlSchemaParserCtxtPtr pctx = xmlSchemaNewParserCtxt(path);
	if (pctx == NULL) return NULL;
	xmlSchemaSetParserStructuredErrors(pctx, pias_struct_err, &eb);
	xmlSchemaPtr s = xmlSchemaParse(pctx);
	xmlSchemaFreeParserCtxt(pctx);
	if (s == NULL) {
		snprintf(errout, errcap, "%s", eb.buf);
	}
	return s;
}

// returns 0 valid, 1 invalid (messages in errout), -1 internal/parse error
static int pias_validate(xmlSchemaPtr schema, const char *data, int len, char *errout, size_t errcap) {
	pias_errbuf eb;
	memset(&eb, 0, sizeof(eb));
	xmlDocPtr doc = xmlReadMemory(data, len, "instance.xml", NULL,
		XML_PARSE_NONET | XML_PARSE_NOERROR | XML_PARSE_NOWARNING);
	if (doc == NULL) {
		snprintf(errout, errcap, "document ilizibil");
		return -1;
	}
	xmlSchemaValidCtxtPtr vctx = xmlSchemaNewValidCtxt(schema);
	if (vctx == NULL) {
		xmlFreeDoc(doc);
		snprintf(errout, errcap, "context de validare indisponibil");
		return -1;
	}
	xmlSchemaSetValidStructuredErrors(vctx, pias_struct_err, &eb);
	int rc = xmlSchemaValidateDoc(vctx, doc);
	xmlSchemaFreeValidCtxt(vctx);
	xmlFreeDoc(doc);
	if (rc == 0) return 0;
	snprintf(errout, errcap, "%s", eb.buf);
	return rc > 0 ? 1 : -1;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"
)

var initOnce sync.Once

// InitLibxml restricts libxml2 resource loading to files under allowedDir. It must be
// called before the first schema is compiled.
func InitLibxml(allowedDir string) error {
	abs, err := filepath.Abs(allowedDir)
	if err != nil {
		return err
	}
	cs := C.CString(abs)
	defer C.free(unsafe.Pointer(cs))
	initOnce.Do(func() { C.pias_init(cs) })
	return nil
}

// ValidationError carries the (redacted-by-construction) libxml2 messages.
type ValidationError struct {
	Schema  string
	Details string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("document invalid fata de %s: %s", e.Schema, e.Details)
}

var ErrInternal = errors.New("validator intern indisponibil")

// Schema is a compiled XML Schema 1.0. A mutex serializes use of the compiled object.
type Schema struct {
	Name string
	ptr  C.xmlSchemaPtr
	mu   sync.Mutex
}

// CompileSchema compiles the XSD at path. Referenced includes must also live under the
// allowed directory.
func CompileSchema(path string) (*Schema, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	cs := C.CString(abs)
	defer C.free(unsafe.Pointer(cs))
	var errbuf [4096]C.char
	p := C.pias_compile(cs, &errbuf[0], C.size_t(len(errbuf)))
	if p == nil {
		return nil, fmt.Errorf("schema %s nu se compileaza: %s", filepath.Base(path), C.GoString(&errbuf[0]))
	}
	return &Schema{Name: filepath.Base(path), ptr: p}, nil
}

// Validate checks a document against the schema.
func (s *Schema) Validate(doc []byte) error {
	if len(doc) == 0 {
		return &ValidationError{Schema: s.Name, Details: "document gol"}
	}
	var errbuf [4096]C.char
	s.mu.Lock()
	rc := C.pias_validate(s.ptr, (*C.char)(unsafe.Pointer(&doc[0])), C.int(len(doc)), &errbuf[0], C.size_t(len(errbuf)))
	s.mu.Unlock()
	switch rc {
	case 0:
		return nil
	case 1:
		return &ValidationError{Schema: s.Name, Details: strings.TrimSpace(C.GoString(&errbuf[0]))}
	default:
		return fmt.Errorf("%w: %s", ErrInternal, C.GoString(&errbuf[0]))
	}
}
