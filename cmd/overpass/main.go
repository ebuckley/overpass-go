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
// -data reads any of three forms: OSM interchange XML, the snapshot -save
// writes, or the database -index writes. Parsing XML dominates the start of
// every run over one extract, and the other two are the same store without
// the parser:
//
//	overpass -data area.osm -save area.snap        # convert once
//	overpass -data area.snap 'node[amenity=cafe]; out;'
//
// The difference between the two is where the elements live while the query
// runs. A snapshot is read back into memory in full, so it saves the parse
// and nothing else. A database is memory-mapped and read as the query asks
// for elements, so the extract never has to fit in memory at once:
//
//	overpass -data area.osm -index area.db         # build once
//	overpass -data area.db 'node[amenity=cafe]; out;'
//
// -index also builds the reverse-membership indexes, which make recurse's
// `<`, `<<` and `w(bn)` a seek instead of a scan of every way or relation.
//
// This is the only main package in the repository. It adds no behavior: it
// is flag parsing, store.LoadOSMXML and engine.RunQL, so that a difference
// between this command's output and the real instance's output is a
// difference in the engine and nowhere else.
package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"overpass-go/engine"
	"overpass-go/store"
	"overpass-go/store/boltstore"
)

func main() {
	dataPath := flag.String("data", "-", "OSM XML file to query; \"-\" is stdin")
	queryPath := flag.String("q", "", "file to read the query from, instead of the argument")
	asXML := flag.String("lang", "ql", "query language: \"ql\" or \"xml\"")
	savePath := flag.String("save", "", "write the data to this file as a snapshot, which -data reads back faster than XML")
	indexPath := flag.String("index", "", "write the data to this file as a database, which -data reads without holding it all in memory")
	timestamp := flag.String("timestamp", "", "the <meta osm_base> stamp; the input's own is used when this is empty")
	verbose := flag.Bool("v", false, "report the element counts and the elapsed time on stderr")

	flag.Usage = func() {
		out := flag.CommandLine.Output()
		_, err := fmt.Fprintf(out, "usage: %s [flags] [query]\n\n", os.Args[0])
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprint(out, "Runs one Overpass query over an OSM XML extract, a snapshot or a database.\n"+
			"The data arrives on stdin unless -data names a file. The query is the\n"+
			"argument, or -q's file, or stdin when the data came from a file. With\n"+
			"-save or -index and no query the command only converts the data.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if err := run(*dataPath, *queryPath, *savePath, *indexPath, flag.Args(), *asXML, *timestamp, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, "overpass: "+err.Error())
		os.Exit(1)
	}
}

func run(dataPath, queryPath, savePath, indexPath string, args []string, lang, timestamp string, verbose bool) error {
	if lang != "ql" && lang != "xml" {
		return fmt.Errorf("unknown query language %q: use \"ql\" or \"xml\"", lang)
	}

	// With -save or -index the query is optional: converting an extract is
	// a whole job of its own, and demanding a query to do it would be a lie.
	converting := savePath != "" || indexPath != ""
	var query string
	var err error
	if !converting || len(args) > 0 || queryPath != "" {
		query, err = readQuery(queryPath, args, dataPath == "-")
		if err != nil {
			return err
		}
	}

	// A database is the one input the command does not read into memory, so
	// it takes a path of its own through the whole function.
	if isDatabase(dataPath) {
		if converting {
			return fmt.Errorf("%s is already a database: -save and -index convert from XML or a snapshot", dataPath)
		}
		return runOverDatabase(dataPath, query, lang, timestamp, verbose)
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

	// The stamp travels into whichever form is written, so that a document
	// made from it carries the same <meta osm_base> as one made from the
	// XML it came from.
	if savePath != "" {
		if err := saveSnapshot(savePath, txn, timestamp, verbose); err != nil {
			return err
		}
	}
	if indexPath != "" {
		if err := saveDatabase(indexPath, txn, timestamp, verbose); err != nil {
			return err
		}
	}
	if converting && query == "" {
		return nil
	}

	return runQuery(query, txn, lang, timestamp, verbose)
}

// runQuery is the half of a run that does not care where the data came
// from: one query, one store.Transaction, one document on stdout.
func runQuery(query string, txn store.Transaction, lang, timestamp string, verbose bool) error {
	// Buffer the document: engine writes it a piece at a time, and one
	// write syscall per <tag> element is the slowest part of a large answer.
	out := bufio.NewWriter(os.Stdout)
	opts := engine.Options{Timestamp: timestamp}

	queryStart := time.Now()
	var result *engine.Result
	var err error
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

// runOverDatabase is the whole run against a bbolt database: one read
// transaction for the length of one query, which is the shape
// store/boltstore's doc comment argues for and which the C++ gets from its
// own read token — every statement of the query then sees the same data.
func runOverDatabase(path, query, lang, timestamp string, verbose bool) error {
	if query == "" {
		return fmt.Errorf("no query: give it as the argument or with -q")
	}

	start := time.Now()
	db, err := boltstore.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	txn, err := db.Read()
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	defer txn.Close()

	if timestamp == "" {
		timestamp = db.OSMBase()
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "opened %s in %s\n", path, time.Since(start).Round(time.Millisecond))
	}

	err = runQuery(query, txn, lang, timestamp, verbose)

	// A value that did not decode was dropped, because store.Transaction has
	// nowhere to report one; see boltstore.Tx.Err. Saying so here is the
	// difference between a wrong answer and a wrong answer with a reason.
	if decodeErr := txn.Err(); decodeErr != nil {
		fmt.Fprintln(os.Stderr, "overpass: the database is damaged and some elements were skipped: "+decodeErr.Error())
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

// loadData reads the extract in whichever of the two forms it arrives in,
// and reports the osm_base stamp it carries.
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
	if isSnapshot(buffered) {
		txn, base, err := store.Load(buffered)
		if err != nil {
			return nil, "", fmt.Errorf("reading %s: %w", path, err)
		}
		return txn, base, nil
	}

	base := peekOSMBase(buffered)
	txn, err := store.LoadOSMXML(buffered)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", path, err)
	}
	return txn, base, nil
}

// saveDatabase writes the store to path as a bbolt database. Unlike
// saveSnapshot it does not write through a temporary file: boltstore.Create
// replaces the contents of whatever is at the path inside one transaction,
// so a failed run leaves a database that is either the old one or the new
// one and never a half of either.
func saveDatabase(path string, txn *store.MemTransaction, osmBase string, verbose bool) error {
	start := time.Now()
	if err := boltstore.Create(path, txn, osmBase); err != nil {
		return err
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "wrote %s in %s\n", path, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// isDatabase reports whether path names a bbolt database, by the magic
// number in its first meta page (bolt's own db.go: page header is 16 bytes,
// and the meta that follows opens with 0xED0CDAED).
//
// It is a file test and not a stream test, unlike isSnapshot: a database is
// memory-mapped and read out of order, so it cannot arrive on stdin at all.
func isDatabase(path string) bool {
	if path == "-" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [20]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	const boltMagic = 0xED0CDAED
	return binary.LittleEndian.Uint32(head[16:]) == boltMagic
}

// saveSnapshot writes the store to path. It writes a whole file or none: a
// half-written snapshot that a later run reads back as a smaller extract is
// the one failure of this format that is silent.
func saveSnapshot(path string, txn *store.MemTransaction, osmBase string, verbose bool) error {
	start := time.Now()
	f, err := os.CreateTemp(filepath.Dir(path), ".overpass-snapshot-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once the rename below succeeded

	out := bufio.NewWriter(f)
	if err := store.Save(out, txn, osmBase); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := out.Flush(); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "wrote %s in %s\n", path, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// isSnapshot reports whether the stream is a store snapshot rather than OSM
// XML, without consuming anything. A snapshot as store.Save writes it begins
// with the gzip magic; an uncompressed one, which store.Load also accepts,
// carries its magic string in the gob-encoded header near the front.
func isSnapshot(r *bufio.Reader) bool {
	head, _ := r.Peek(64) // a short read is not an error here; the match just fails
	if len(head) >= 2 && head[0] == 0x1f && head[1] == 0x8b {
		return true
	}
	return bytes.Contains(head, []byte("overpass-go/store"))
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
