// Command overpass converts an OSM extract to a database or runs one
// Overpass query and writes the result document to stdout.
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
// -data reads OSM interchange XML, OSM PBF, the snapshot -save writes, or
// the database -index writes. The input format is detected from its content.
// -data-format overture-places selects Overture Places GeoJSONSeq input.
// Each extract reader sends one element at a time to one sink. The sink is
// an in-memory store for an immediate query or the streaming database writer
// for -index.
//
// A snapshot is read back into memory in full when it is queried directly,
// so it saves the XML parse and nothing else:
//
//	overpass -data area.osm -save area.snap        # convert once
//	overpass -data area.snap 'node[amenity=cafe]; out;'
//
// The difference between the two is where the elements live while the query
// runs. A snapshot is read back into memory in full, so it saves the parse
// and nothing else. A database is memory-mapped and read as the query asks
// for elements, so the extract never has to fit in memory at once:
//
//	overpass -data new-zealand-latest.osm.pbf -index nz.db
//	overpass -data nz.db 'node[amenity=cafe](-41.30,174.76,-41.28,174.79); out;'
//
// -index also builds the reverse-membership indexes, which make recurse's
// `<`, `<<` and `w(bn)` a seek instead of a scan of every way or relation.
//
// This is the only main package in the repository. It selects a reader and
// sink, then gives the resulting transaction and query to the engine. Query
// behavior stays in the engine and not in this command.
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
	"strconv"
	"strings"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
	"github.com/ebuckley/overpass-go/store/overture"
	"github.com/ebuckley/overpass-go/store/pbf"
)

type dataInput struct {
	path            string
	format          string
	overtureRelease string
	busRoutesFrom   string
}

// writerOptions parses binary byte units. An empty value selects the writer
// default; zero and negative values are invalid rather than unlimited.
func writerOptions(memory, temp string) (boltstore.WriterOptions, error) {
	opts := boltstore.WriterOptions{TempDir: temp}
	if memory == "" {
		return opts, nil
	}
	units := map[string]int64{"B": 1, "K": 1 << 10, "KB": 1 << 10, "KIB": 1 << 10, "M": 1 << 20, "MB": 1 << 20, "MIB": 1 << 20, "G": 1 << 30, "GB": 1 << 30, "GIB": 1 << 30}
	s := strings.ToUpper(strings.TrimSpace(memory))
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return opts, fmt.Errorf("invalid -index-memory %q", memory)
	}
	n, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil || n <= 0 {
		return opts, fmt.Errorf("invalid -index-memory %q", memory)
	}
	unit, ok := units[s[i:]]
	if !ok {
		return opts, fmt.Errorf("invalid -index-memory unit in %q", memory)
	}
	if n > int64(^uint64(0)>>1)/unit {
		return opts, fmt.Errorf("-index-memory %q is too large", memory)
	}
	opts.SortMemoryBytes = n * unit
	return opts, nil
}

func main() {
	dataPath := flag.String("data", "-", "extract or database to query; \"-\" is stdin")
	dataFormat := flag.String("data-format", "auto", "input format: auto, overture-places (file), overture (directory), or overture-nz (download and index)")
	overtureRelease := flag.String("overture-release", "", "Overture release (overture-nz defaults to latest)")
	busRoutesFrom := flag.String("bus-routes-from", "", "OSM database with bus routes to add to an Overture import")
	queryPath := flag.String("q", "", "file to read the query from, instead of the argument")
	asXML := flag.String("lang", "ql", "query language: \"ql\" or \"xml\"")
	savePath := flag.String("save", "", "write the data to this file as a snapshot, which -data reads back faster than XML")
	indexPath := flag.String("index", "", "write the data to this file as a database, which -data reads without holding it all in memory")
	timestamp := flag.String("timestamp", "", "the <meta osm_base> stamp; the input's own is used when this is empty")
	verbose := flag.Bool("v", false, "report the element counts and the elapsed time on stderr")
	indexMemory := flag.String("index-memory", "", "memory for all index sort keys, for example 512MiB")
	indexTemp := flag.String("index-temp", "", "directory for temporary index sort runs")

	flag.Usage = func() {
		out := flag.CommandLine.Output()
		_, err := fmt.Fprintf(out, "usage: %s [flags] [query]\n\n", os.Args[0])
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprint(out, "Runs one Overpass query over an extract, a snapshot or a database.\n"+
			"The data arrives on stdin unless -data names a file. The query is the\n"+
			"argument, or -q's file, or stdin when the data came from a file. With\n"+
			"-save or -index and no query the command only converts the data.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	options, err := writerOptions(*indexMemory, *indexTemp)
	if err != nil {
		fmt.Fprintln(os.Stderr, "overpass: "+err.Error())
		os.Exit(1)
	}
	input := dataInput{path: *dataPath, format: *dataFormat, overtureRelease: *overtureRelease, busRoutesFrom: *busRoutesFrom}
	if err := runWithWriterOptions(input, *queryPath, *savePath, *indexPath, flag.Args(), *asXML, *timestamp, *verbose, options); err != nil {
		fmt.Fprintln(os.Stderr, "overpass: "+err.Error())
		os.Exit(1)
	}
}

func run(dataPath, queryPath, savePath, indexPath string, args []string, lang, timestamp string, verbose bool) error {
	return runWithWriterOptions(dataInput{path: dataPath, format: "auto"}, queryPath, savePath, indexPath, args, lang, timestamp, verbose, boltstore.WriterOptions{})
}

func runWithWriterOptions(input dataInput, queryPath, savePath, indexPath string, args []string, lang, timestamp string, verbose bool, options boltstore.WriterOptions) error {
	if lang != "ql" && lang != "xml" {
		return fmt.Errorf("unknown query language %q: use \"ql\" or \"xml\"", lang)
	}
	if input.format == "overture-nz" {
		if indexPath == "" || savePath != "" || queryPath != "" || len(args) > 0 || timestamp != "" {
			return fmt.Errorf("overture-nz requires -index and does not accept queries, -timestamp or -save")
		}
		return updateNZ(input, indexPath, verbose, options)
	}
	if input.format != "auto" && input.format != "overture-places" && input.format != "overture" {
		return fmt.Errorf("unknown data format %q: use auto, overture-places, overture, or overture-nz", input.format)
	}
	if input.busRoutesFrom != "" && input.format != "overture" {
		return fmt.Errorf("-bus-routes-from requires -data-format overture")
	}
	if input.format == "overture" && savePath != "" {
		return fmt.Errorf("use -index to retain Overture source metadata")
	}
	if savePath != "" && indexPath != "" {
		return fmt.Errorf("use -save or -index, not both")
	}

	// With -save or -index the query is optional: converting an extract is
	// a whole job of its own, and demanding a query to do it would be a lie.
	converting := savePath != "" || indexPath != ""
	var query string
	var err error
	if !converting || len(args) > 0 || queryPath != "" {
		query, err = readQuery(queryPath, args, input.path == "-")
		if err != nil {
			return err
		}
	}

	// A database is the one input the command does not read into memory, so
	// it takes a path of its own through the whole function.
	if input.format == "auto" && isDatabase(input.path) {
		if converting {
			return fmt.Errorf("%s is already a database: -save and -index convert from an extract", input.path)
		}
		return runOverDatabase(input.path, query, lang, timestamp, verbose)
	}

	if indexPath != "" {
		if err := indexData(input, indexPath, timestamp, verbose, options); err != nil {
			return err
		}
		if query == "" {
			return nil
		}
		return runOverDatabase(indexPath, query, lang, timestamp, verbose)
	}

	start := time.Now()
	txn := store.NewMemTransaction()
	counts := &countingSink{sink: txn}
	base, err := input.read(counts)
	if err != nil {
		return err
	}
	if timestamp == "" {
		timestamp = base
	}
	if verbose {
		counts.report("loaded", start)
	}

	// The stamp travels into the snapshot, so that a document made from it
	// carries the same <meta osm_base> as one made from the extract.
	if savePath != "" {
		if err := saveSnapshot(savePath, txn, timestamp, verbose); err != nil {
			return err
		}
	}
	if converting && query == "" {
		return nil
	}

	return runQuery(query, txn, lang, engine.Options{Timestamp: timestamp, Attribution: input.attribution()}, verbose)
}

// runQuery is the half of a run that does not care where the data came
// from: one query, one store.Transaction, one document on stdout.
func runQuery(query string, txn store.Transaction, lang string, opts engine.Options, verbose bool) error {
	// Buffer the document: engine writes it a piece at a time, and one
	// write syscall per <tag> element is the slowest part of a large answer.
	out := bufio.NewWriter(os.Stdout)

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

	err = runQuery(query, txn, lang, engine.Options{Timestamp: timestamp, Attribution: db.Attribution()}, verbose)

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

// read streams the selected or detected extract format into sink.
func (input dataInput) read(sink store.Sink) (string, error) {
	if input.format == "overture" {
		return input.readOverture(sink)
	}
	path := input.path
	var in io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}

	// A PBF BlobHeader can be at most 64 KiB. Keep enough look-ahead to
	// identify the format without consuming any of the reader's input.
	buffered := bufio.NewReaderSize(in, (64<<10)+4)
	var base string
	var err error
	switch {
	case input.format == "overture-places":
		err = overture.ReadPlaces(buffered, sink)
	case isSnapshot(buffered):
		base, err = store.ReadSnapshot(buffered, sink)
	case pbf.Is(buffered):
		if path == "-" {
			return "", fmt.Errorf("PBF input must be a file named by -data")
		}
		base, err = pbf.Read(buffered, sink)
	default:
		base = peekOSMBase(buffered)
		err = store.ReadOSMXML(buffered, sink)
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	return base, nil
}

func (input dataInput) readOverture(sink store.Sink) (string, error) {
	var base string
	if input.busRoutesFrom != "" {
		var err error
		base, err = readBusRoutes(input.busRoutesFrom, sink)
		if err != nil {
			return "", err
		}
	}
	return base, overture.ReadDirectory(input.path, sink)
}

func readBusRoutes(path string, sink store.Sink) (string, error) {
	db, err := boltstore.Open(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		return "", err
	}
	defer tx.Close()
	// Route members are discovered in traversal order. Sort this small subset
	// before writing so bbolt can fill its pages with ascending keys.
	routes := store.NewMemTransaction()
	missing := overture.BusRoutes(tx, routes)
	if err := tx.Err(); err != nil {
		return "", err
	}
	if missing > 0 {
		fmt.Fprintf(os.Stderr, "bus route import skipped %d missing OSM member references\n", missing)
	}
	for node := range routes.Nodes(store.All()) {
		sink.PutNode(node)
	}
	for way := range routes.Ways(store.All()) {
		sink.PutWay(way)
	}
	for relation := range routes.Relations(store.All()) {
		sink.PutRelation(relation)
	}
	return db.OSMBase(), nil
}

func (input dataInput) attribution() string {
	if input.format == "auto" {
		return ""
	}
	notice := "Data from Overture Maps Foundation"
	if input.overtureRelease != "" {
		notice += " (release " + input.overtureRelease + ")"
	}
	notice += ". See https://docs.overturemaps.org/attribution/."
	if input.busRoutesFrom != "" {
		notice += " Bus routes and their members are from OpenStreetMap contributors, available under ODbL."
	}
	return notice
}

// indexData streams one extract to a temporary database and renames it only
// after both the reader and the writer succeed. A failed run therefore
// leaves the old database or no database, never a partial replacement.
func indexData(input dataInput, indexPath, timestamp string, verbose bool, options boltstore.WriterOptions) error {
	start := time.Now()
	f, err := os.CreateTemp(filepath.Dir(indexPath), ".overpass-index-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	defer os.Remove(tmp)

	writer, err := boltstore.NewWriterWithOptions(tmp, "", options)
	if err != nil {
		return err
	}
	counts := &countingSink{sink: writer}
	base, readErr := input.read(counts)
	if readErr != nil {
		writer.Abort()
		return readErr
	}
	if timestamp == "" {
		timestamp = base
	}
	writer.SetOSMBase(timestamp)
	if notice := input.attribution(); notice != "" {
		writer.SetAttribution(notice)
	}
	if closeErr := writer.Close(); closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp, indexPath); err != nil {
		return fmt.Errorf("writing %s: %w", indexPath, err)
	}
	if verbose {
		counts.report("indexed", start)
	}
	return nil
}

// countingSink adds progress totals without retaining an element. The
// reader still sees one sink, and the wrapped sink decides where data lives.
type countingSink struct {
	sink                   store.Sink
	nodes, ways, relations uint64
}

func (s *countingSink) PutNode(n datatypes.NodeSkeleton) {
	s.nodes++
	s.sink.PutNode(n)
}

func (s *countingSink) PutWay(w datatypes.WaySkeleton) {
	s.ways++
	s.sink.PutWay(w)
}

func (s *countingSink) PutRelation(r datatypes.RelationSkeleton) {
	s.relations++
	s.sink.PutRelation(r)
}

func (s *countingSink) report(verb string, start time.Time) {
	fmt.Fprintf(os.Stderr, "%s %d nodes, %d ways, %d relations in %s\n", verb,
		s.nodes, s.ways, s.relations, time.Since(start).Round(time.Millisecond))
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
