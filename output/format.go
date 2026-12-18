package output

import (
	"fmt"
	"io"
)

// Format identifies a supported output format. Its name, media type,
// option validation, and fresh handler construction stay together. This ports
// Output_Handler_Parser lookup (map_ql_parser.cc:396-416), XML construction
// (output_xml_factory.cc:31-39), and JSON construction
// (output_json_factory.cc:38-54).
type Format uint8

const (
	// FormatXML writes the osm3s XML document.
	FormatXML Format = iota
	// FormatJSON writes the Overpass JSON document.
	FormatJSON
)

// Name returns the exact, case-sensitive query format name.
func (f Format) Name() string {
	switch f {
	case FormatXML:
		return "xml"
	case FormatJSON:
		return "json"
	default:
		return ""
	}
}

// ContentType returns the exact media type for f: output_json.cc:25-29 and
// output_xml.cc:25-29.
func (f Format) ContentType() string {
	if f == FormatJSON {
		return "application/json"
	}
	return "application/osm3s+xml"
}

// Lookup resolves a case-sensitive output format name, as the C++ factory
// registry does (map_ql_parser.cc:396-416). The empty name is XML only where
// the caller defines it as an omitted setting.
func Lookup(name string) (Format, bool) {
	switch name {
	case "xml":
		return FormatXML, true
	case "json":
		return FormatJSON, true
	default:
		return FormatXML, false
	}
}

// HandlerOptions are request options that affect document framing.
type HandlerOptions struct {
	JSONP       string
	Attribution string
}

// Config is a validated handler configuration.
type Config struct {
	jsonp       string
	attribution string
}

const osmAttribution = "The data included in this document is from www.openstreetmap.org. The data is made available under ODbL."

// Configure validates options before a handler writes output. XML ignores
// JSONP, as output_xml_factory.cc does. JSONP validation ports
// output_json_factory.cc:38-54.
func (f Format) Configure(opts HandlerOptions) (Config, error) {
	if f != FormatJSON {
		return Config{attribution: opts.Attribution}, nil
	}
	for _, r := range opts.JSONP {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.') {
			return Config{}, fmt.Errorf(`Parameter "jsonp" must contain only letters, digits, or the underscore.`)
		}
	}
	return Config{jsonp: opts.JSONP, attribution: opts.Attribution}, nil
}

// NewHandler constructs a new request-local handler.
func (f Format) NewHandler(w io.Writer, cfg Config) Handler {
	if f == FormatJSON {
		handler := NewJSON(w, cfg.jsonp)
		if cfg.attribution != "" {
			handler.attribution = cfg.attribution
		}
		return handler
	}
	handler := NewXML(w)
	if cfg.attribution != "" {
		handler.attribution = cfg.attribution
	}
	return handler
}
