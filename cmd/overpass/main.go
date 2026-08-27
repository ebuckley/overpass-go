// Command overpass runs one Overpass query over an OSM XML extract and
// writes the result document to stdout.
//
// It is the thin vertical slice over real data: the pipeline is a curl of
// the public instance's map call into this command's stdin, with the query
// as the argument.
//
//	curl -o area.osm 'https://overpass-api.de/api/map?bbox=13.40,52.51,13.41,52.52'
//	overpass -data area.osm 'node[amenity=cafe]; out;'
//
//	curl -s 'https://overpass-api.de/api/map?bbox=...' | overpass 'node[amenity=cafe]; out;'
//
// The data is read into a store.MemTransaction, which holds every element in
// memory and which every statement scans in full, because this rewrite has
// no tile index (PLAN.md, Phase 1). Both costs grow with the size of the
// extract and not with the size of the answer, so keep the bounding box
// small. A few hundred thousand elements is comfortable; ten million will
// not fit.
//
// This is the only main package in the repository. It adds no behavior: it
// is flag parsing, store.LoadOSMXML and engine.RunQL, so that a difference
// between this command's output and the real instance's output is a
// difference in the engine and nowhere else.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"overpass-go/engine"
	"overpass-go/store"
)

func main() {
	dataPath := flag.String("data", "-", "OSM XML file to query; \"-\" is stdin")
	queryPath := flag.String("q", "", "file to read the query from, instead of the argument")
	asXML := flag.String("lang", "ql", "query language: \"ql\" or \"xml\"")
	timestamp := flag.String("timestamp", "", "the <meta osm_base> stamp; the input's own is used when this is empty")
	verbose := flag.Bool("v", false, "report the element counts and the elapsed time on stderr")

	flag.Usage = func() {
		out := flag.CommandLine.Output()
		_, err := fmt.Fprintf(out, "usage: %s [flags] [query]\n\n", os.Args[0])
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprint(out, "Runs one Overpass query over an OSM XML extract.\n"+
			"The data arrives on stdin unless -data names a file. The query is the\n"+
			"argument, or -q's file, or stdin when the data came from a file.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if err := run(*dataPath, *queryPath, flag.Args(), *asXML, *timestamp, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, "overpass: "+err.Error())
		os.Exit(1)
	}
}

func run(dataPath, queryPath string, args []string, lang, timestamp string, verbose bool) error {
	if lang != "ql" && lang != "xml" {
		return fmt.Errorf("unknown query language %q: use \"ql\" or \"xml\"", lang)
	}

	query, err := readQuery(queryPath, args, dataPath == "-")
	if err != nil {
		return err
	}

	start := time.Now()
	txn, base, err := loadData(dataPath)
	if err != nil {
		return err
	}
	if timestamp == "" {
		timestamp = base
	}
	if verbose {
		nodes, ways, relations := txn.Counts()
		fmt.Fprintf(os.Stderr, "loaded %d nodes, %d ways, %d relations in %s\n",
			nodes, ways, relations, time.Since(start).Round(time.Millisecond))
	}

	// Buffer the document: engine writes it a piece at a time, and one
	// write syscall per <tag> element is the slowest part of a large answer.
	out := bufio.NewWriter(os.Stdout)
	opts := engine.Options{Timestamp: timestamp}

	queryStart := time.Now()
	var result *engine.Result
	if lang == "xml" {
		result, err = engine.RunXML(query, txn, out, opts)
	} else {
		result, err = engine.RunQL(query, txn, out, opts)
	}
	if flushErr := out.Flush(); err == nil {
		err = flushErr
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "query ran in %s\n", time.Since(queryStart).Round(time.Millisecond))
	}

	// A static error means nothing executed and the document is empty. That
	// is the statement contract (PLAN.md §1.1), and it looks exactly like
	// "no element matched" unless the command says otherwise.
	if result != nil && result.Errors != nil {
		for _, msg := range result.Errors.StaticErrors() {
			fmt.Fprintln(os.Stderr, "static error: "+msg)
		}
		if result.Errors.HasStaticError() {
			os.Exit(2)
		}
	}
	return err
}

// readQuery finds the query text. The argument comes first, then -q's file,
// then stdin — but only when the data did not already claim stdin.
func readQuery(queryPath string, args []string, dataIsStdin bool) (string, error) {
	if len(args) > 0 {
		if queryPath != "" {
			return "", fmt.Errorf("give the query as the argument or with -q, not both")
		}
		return strings.Join(args, " "), nil
	}
	if queryPath != "" {
		text, err := os.ReadFile(queryPath)
		if err != nil {
			return "", err
		}
		return string(text), nil
	}
	if dataIsStdin {
		return "", fmt.Errorf("no query: stdin is the data, so the query must be the argument or -q's file")
	}
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return string(text), nil
}

// loadData reads the extract, and reports the osm_base stamp it carries.
func loadData(path string) (*store.MemTransaction, string, error) {
	var in io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		in = f
	}

	buffered := bufio.NewReader(in)
	base := peekOSMBase(buffered)

	txn, err := store.LoadOSMXML(buffered)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", path, err)
	}
	return txn, base, nil
}

var osmBasePattern = regexp.MustCompile(`<meta osm_base="([^"]*)"`)

// peekOSMBase reads the extract's own <meta osm_base="..."/> out of the head
// of the stream, without consuming it: an extract the public instance served
// carries the stamp of the database it came from, and reusing it is what
// makes this command's document and that instance's document comparable.
// store.LoadOSMXML ignores the element, and a file that has none (a hand
// written fixture, an osmium conversion) gives "".
func peekOSMBase(r *bufio.Reader) string {
	head, _ := r.Peek(4096) // a short read is not an error here; the match just fails
	if match := osmBasePattern.FindSubmatch(head); match != nil {
		return string(match[1])
	}
	return ""
}
