package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenPrinting/goipp"
)

type job struct {
	attrs           goipp.Attributes
	name            string
	user            string
	state           int
	backendID       int
	canonicalID     int
	cancelRequested bool
	created         time.Time
	processing      time.Time
	completed       time.Time
}

type bridge struct {
	backendHTTP string
	backendIPP  string
	publicURI   string
	nextID      uint32
	mu          sync.Mutex
	jobs        map[int]*job
	documents   map[string]int
	client      *http.Client
	startTime   time.Time
}

func (b *bridge) newJobID() int {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.mu.Unlock()
	return int(id)
}

func stringsAttr(name string, tag goipp.Tag, vals ...string) goipp.Attribute {
	values := make([]goipp.Value, len(vals))
	for i, v := range vals {
		values[i] = goipp.String(v)
	}
	return goipp.MakeAttr(name, tag, values[0], values[1:]...)
}

func intsAttr(name string, tag goipp.Tag, vals ...int) goipp.Attribute {
	values := make([]goipp.Value, len(vals))
	for i, v := range vals {
		values[i] = goipp.Integer(v)
	}
	return goipp.MakeAttr(name, tag, values[0], values[1:]...)
}

func opAttrs(resp *goipp.Message) {
	resp.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	resp.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
}

func mediaSize(x, y int) goipp.Collection {
	return goipp.Collection{
		goipp.MakeAttribute("x-dimension", goipp.TagInteger, goipp.Integer(x)),
		goipp.MakeAttribute("y-dimension", goipp.TagInteger, goipp.Integer(y)),
	}
}

func mediaCol(name string, x, y int, source, mediaType string) goipp.Collection {
	return goipp.Collection{
		goipp.MakeAttribute("media-size", goipp.TagBeginCollection, mediaSize(x, y)),
		stringsAttr("media-size-name", goipp.TagKeyword, name),
		// brlaser v6 PPD ImageableArea is 8pt from the left, right, and
		// bottom and 16pt from the top for A4, A5, and Letter. IPP media
		// margins use hundredths of a millimeter: 8pt=282 and 16pt=564.
		goipp.MakeAttribute("media-bottom-margin", goipp.TagInteger, goipp.Integer(282)),
		goipp.MakeAttribute("media-left-margin", goipp.TagInteger, goipp.Integer(282)),
		goipp.MakeAttribute("media-right-margin", goipp.TagInteger, goipp.Integer(282)),
		goipp.MakeAttribute("media-top-margin", goipp.TagInteger, goipp.Integer(564)),
		stringsAttr("media-source", goipp.TagKeyword, source),
		stringsAttr("media-type", goipp.TagKeyword, mediaType),
	}
}

func collectionAttr(name string, cols ...goipp.Collection) goipp.Attribute {
	a := goipp.MakeAttribute(name, goipp.TagBeginCollection, cols[0])
	for _, c := range cols[1:] {
		a.Values.Add(goipp.TagBeginCollection, c)
	}
	return a
}

func printerAttrs(uri string, uptime int) goipp.Attributes {
	a4 := mediaCol("iso_a4_210x297mm", 21000, 29700, "main", "stationery")
	a5 := mediaCol("iso_a5_148x210mm", 14800, 21000, "main", "stationery")
	letter := mediaCol("na_letter_8.5x11in", 21590, 27940, "main", "stationery")
	return goipp.Attributes{
		stringsAttr("printer-uri-supported", goipp.TagURI, uri),
		stringsAttr("uri-authentication-supported", goipp.TagKeyword, "none"),
		stringsAttr("uri-security-supported", goipp.TagKeyword, "none"),
		stringsAttr("printer-name", goipp.TagName, "Brother_AirPrint_Bridge_2"),
		stringsAttr("printer-info", goipp.TagText, "Brother HL-L2300D AirPrint Fresh"),
		stringsAttr("printer-make-and-model", goipp.TagText, "Brother HL-L2300D AirPrint Bridge"),
		stringsAttr("printer-location", goipp.TagText, "Router"),
		stringsAttr("printer-more-info", goipp.TagURI, strings.Replace(uri, "ipp://", "http://", 1)),
		stringsAttr("printer-uuid", goipp.TagURI, "urn:uuid:0ad77cda-473e-4e50-8c28-edc557a22939"),
		goipp.MakeAttribute("printer-state", goipp.TagEnum, goipp.Integer(3)),
		stringsAttr("printer-state-reasons", goipp.TagKeyword, "none"),
		stringsAttr("printer-state-message", goipp.TagText, "Idle"),
		goipp.MakeAttribute("printer-is-accepting-jobs", goipp.TagBoolean, goipp.Boolean(true)),
		goipp.MakeAttribute("queued-job-count", goipp.TagInteger, goipp.Integer(0)),
		goipp.MakeAttribute("printer-up-time", goipp.TagInteger, goipp.Integer(uptime)),
		stringsAttr("charset-configured", goipp.TagCharset, "utf-8"),
		stringsAttr("charset-supported", goipp.TagCharset, "utf-8", "us-ascii"),
		stringsAttr("natural-language-configured", goipp.TagLanguage, "en"),
		stringsAttr("generated-natural-language-supported", goipp.TagLanguage, "en"),
		stringsAttr("ipp-versions-supported", goipp.TagKeyword, "1.1", "2.0"),
		intsAttr("operations-supported", goipp.TagEnum, 0x0002, 0x0004, 0x0005, 0x0006, 0x0008, 0x0009, 0x000a, 0x000b, 0x0039, 0x003b),
		stringsAttr("compression-supported", goipp.TagKeyword, "none", "gzip"),
		stringsAttr("document-format-default", goipp.TagMimeType, "image/urf"),
		stringsAttr("document-format-supported", goipp.TagMimeType, "image/urf"),
		goipp.MakeAttribute("document-password-supported", goipp.TagInteger, goipp.Integer(1023)),
		goipp.MakeAttribute("color-supported", goipp.TagBoolean, goipp.Boolean(false)),
		goipp.MakeAttribute("copies-default", goipp.TagInteger, goipp.Integer(1)),
		goipp.MakeAttribute("copies-supported", goipp.TagRange, goipp.Range{Lower: 1, Upper: 999}),
		intsAttr("finishings-default", goipp.TagEnum, 3),
		intsAttr("finishings-supported", goipp.TagEnum, 3),
		stringsAttr("identify-actions-supported", goipp.TagKeyword, "display", "sound"),
		stringsAttr("job-creation-attributes-supported", goipp.TagKeyword, "copies", "finishings", "ipp-attribute-fidelity", "job-name", "media", "media-col", "orientation-requested", "print-color-mode", "print-quality", "printer-resolution", "sides"),
		goipp.MakeAttribute("media-col-default", goipp.TagBeginCollection, a4),
		collectionAttr("media-col-database", a4, a5, letter),
		collectionAttr("media-col-ready", a4, a5, letter),
		stringsAttr("media-col-supported", goipp.TagKeyword, "media-bottom-margin", "media-left-margin", "media-right-margin", "media-size", "media-size-name", "media-source", "media-top-margin", "media-type"),
		stringsAttr("media-default", goipp.TagKeyword, "iso_a4_210x297mm"),
		stringsAttr("media-ready", goipp.TagKeyword, "iso_a4_210x297mm", "iso_a5_148x210mm", "na_letter_8.5x11in"),
		stringsAttr("media-supported", goipp.TagKeyword, "iso_a4_210x297mm", "iso_a5_148x210mm", "na_letter_8.5x11in"),
		collectionAttr("media-size-supported", mediaSize(21000, 29700), mediaSize(14800, 21000), mediaSize(21590, 27940)),
		stringsAttr("media-source-supported", goipp.TagKeyword, "auto", "main", "manual"),
		stringsAttr("media-type-supported", goipp.TagKeyword, "auto", "envelope", "stationery"),
		goipp.MakeAttribute("orientation-requested-default", goipp.TagEnum, goipp.Integer(3)),
		intsAttr("orientation-requested-supported", goipp.TagEnum, 3, 4, 5, 6),
		stringsAttr("output-bin-default", goipp.TagKeyword, "face-down"),
		stringsAttr("output-bin-supported", goipp.TagKeyword, "face-down"),
		stringsAttr("print-color-mode-default", goipp.TagKeyword, "monochrome"),
		stringsAttr("print-color-mode-supported", goipp.TagKeyword, "monochrome"),
		goipp.MakeAttribute("print-quality-default", goipp.TagEnum, goipp.Integer(4)),
		intsAttr("print-quality-supported", goipp.TagEnum, 3, 4, 5),
		stringsAttr("print-scaling-default", goipp.TagKeyword, "auto"),
		stringsAttr("print-scaling-supported", goipp.TagKeyword, "auto", "auto-fit", "fill", "fit", "none"),
		stringsAttr("printer-device-id", goipp.TagText, "MFG:Brother;MDL:HL-L2300D;CMD:PDF,URF;"),
		goipp.MakeAttribute("printer-input-tray", goipp.TagString, goipp.Binary("type=sheetFeedAutoRemovableTray;mediafeed=0;mediaxfeed=0;maxcapacity=250;level=-2;status=0;name=main")),
		goipp.MakeAttribute("printer-resolution-default", goipp.TagResolution, goipp.Resolution{Xres: 600, Yres: 600, Units: goipp.UnitsDpi}),
		goipp.MakeAttr("printer-resolution-supported", goipp.TagResolution, goipp.Resolution{Xres: 300, Yres: 300, Units: goipp.UnitsDpi}, goipp.Resolution{Xres: 600, Yres: 600, Units: goipp.UnitsDpi}),
		goipp.MakeAttribute("pwg-raster-document-resolution-supported", goipp.TagResolution, goipp.Resolution{Xres: 600, Yres: 600, Units: goipp.UnitsDpi}),
		stringsAttr("pwg-raster-document-sheet-back", goipp.TagKeyword, "normal"),
		stringsAttr("pwg-raster-document-type-supported", goipp.TagKeyword, "black_1", "sgray_8"),
		stringsAttr("sides-default", goipp.TagKeyword, "one-sided"),
		stringsAttr("sides-supported", goipp.TagKeyword, "one-sided", "two-sided-long-edge", "two-sided-short-edge"),
		stringsAttr("urf-supported", goipp.TagKeyword, "CP1", "IS1-4-5-19", "MT1-2-3-4-5-6", "RS600", "V1.4", "W8", "DM1"),
	}
}

func requested(req *goipp.Message) (map[string]bool, bool) {
	want := map[string]bool{}
	all := false
	for _, a := range req.Operation {
		if a.Name != "requested-attributes" {
			continue
		}
		for _, v := range a.Values {
			s := v.V.String()
			want[s] = true
			if s == "all" || s == "printer-description" || s == "printer-status" || s == "job-description" || s == "job-template" {
				all = true
			}
		}
	}
	return want, all || len(want) == 0
}

func attrString(attrs goipp.Attributes, name, fallback string) string {
	for _, a := range attrs {
		if a.Name == name && len(a.Values) > 0 {
			return a.Values[0].V.String()
		}
	}
	return fallback
}

func attrInt(attrs goipp.Attributes, name string) int {
	for _, a := range attrs {
		if a.Name == name && len(a.Values) > 0 {
			if v, ok := a.Values[0].V.(goipp.Integer); ok {
				return int(v)
			}
		}
	}
	return 0
}

func (b *bridge) respond(w http.ResponseWriter, resp *goipp.Message) {
	w.Header().Set("Content-Type", goipp.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	if err := resp.Encode(w); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (b *bridge) ok(req *goipp.Message) *goipp.Message {
	r := goipp.NewResponse(req.Version, goipp.StatusOk, req.RequestID)
	opAttrs(r)
	return r
}

func (b *bridge) getPrinter(req *goipp.Message) *goipp.Message {
	r := b.ok(req)
	want, all := requested(req)
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)
	log.Printf("Get-Printer-Attributes request-id=%d requested=%q all=%t", req.RequestID, strings.Join(names, ","), all)
	uptime := int(time.Since(b.startTime) / time.Second)
	if uptime < 1 {
		uptime = 1
	}
	for _, a := range printerAttrs(b.publicURI, uptime) {
		if all || want[a.Name] {
			r.Printer.Add(a)
		}
	}
	return r
}

func ippRequestID() uint32 {
	id := uint32(time.Now().UnixNano() & 0x7fffffff)
	if id == 0 {
		id = 1
	}
	return id
}

func (b *bridge) createJob(req *goipp.Message) *goipp.Message {
	id := b.newJobID()
	name := attrString(req.Operation, "job-name", "AirPrint Job")
	user := attrString(req.Operation, "requesting-user-name", "mobile")
	now := time.Now()
	newJob := &job{attrs: req.Job.DeepCopy(), name: name, user: user, state: 4, created: now}
	b.mu.Lock()
	b.jobs[id] = newJob
	b.mu.Unlock()
	r := b.ok(req)
	b.addJobAttributes(r, id, *newJob, nil, true)
	return r
}

func jobStateReason(state int, cancelRequested bool) string {
	if cancelRequested && state != 7 {
		return "processing-to-stop-point"
	}
	switch state {
	case 4:
		return "job-data-insufficient"
	case 5:
		return "job-printing"
	case 7:
		return "job-canceled-by-user"
	case 8:
		return "aborted-by-system"
	case 9:
		return "job-completed-successfully"
	default:
		return "none"
	}
}

func jobStateMessage(state int, cancelRequested bool) string {
	if cancelRequested && state != 7 {
		return "Job canceling."
	}
	switch state {
	case 4:
		return "Job created; waiting for document."
	case 5:
		return "Job printing."
	case 7:
		return "Job canceled."
	case 8:
		return "Job aborted."
	case 9:
		return "Job completed."
	default:
		return "Job pending."
	}
}

func (b *bridge) addJobAttributes(r *goipp.Message, id int, j job, want map[string]bool, all bool) {
	attrs := goipp.Attributes{
		goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(id)),
		stringsAttr("job-uri", goipp.TagURI, fmt.Sprintf("%s/jobs/%d", b.publicURI, id)),
		stringsAttr("job-printer-uri", goipp.TagURI, b.publicURI),
		stringsAttr("job-name", goipp.TagName, j.name),
		stringsAttr("job-originating-user-name", goipp.TagName, j.user),
		goipp.MakeAttribute("job-state", goipp.TagEnum, goipp.Integer(j.state)),
		stringsAttr("job-state-reasons", goipp.TagKeyword, jobStateReason(j.state, j.cancelRequested)),
		stringsAttr("job-state-message", goipp.TagText, jobStateMessage(j.state, j.cancelRequested)),
		goipp.MakeAttribute("job-printer-up-time", goipp.TagInteger, goipp.Integer(maxInt(1, int(time.Since(b.startTime)/time.Second)))),
		goipp.MakeAttribute("time-at-creation", goipp.TagInteger, goipp.Integer(maxInt(0, int(j.created.Sub(b.startTime)/time.Second)))),
	}
	if !j.processing.IsZero() {
		attrs = append(attrs, goipp.MakeAttribute("time-at-processing", goipp.TagInteger, goipp.Integer(maxInt(0, int(j.processing.Sub(b.startTime)/time.Second)))))
	}
	if !j.completed.IsZero() {
		attrs = append(attrs, goipp.MakeAttribute("time-at-completed", goipp.TagInteger, goipp.Integer(maxInt(0, int(j.completed.Sub(b.startTime)/time.Second)))))
	}
	for _, a := range attrs {
		if all || want == nil || want[a.Name] || a.Name == "job-id" || a.Name == "job-uri" || a.Name == "job-state" || a.Name == "job-state-reasons" {
			r.Job.Add(a)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (b *bridge) forward(doc io.Reader, format, compression, name string, attrs goipp.Attributes) (*goipp.Message, error) {
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpPrintJob, ippRequestID())
	req.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	req.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	req.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, b.backendIPP))
	req.Operation.Add(stringsAttr("requesting-user-name", goipp.TagName, "mobile"))
	req.Operation.Add(stringsAttr("job-name", goipp.TagName, name))
	req.Operation.Add(stringsAttr("document-format", goipp.TagMimeType, format))
	if compression != "" && compression != "none" {
		req.Operation.Add(stringsAttr("compression", goipp.TagKeyword, compression))
	}
	req.Job = attrs.DeepCopy()
	return b.doBackend(req, doc)
}

func (b *bridge) doBackend(req *goipp.Message, doc io.Reader) (*goipp.Message, error) {
	header, err := req.EncodeBytes()
	if err != nil {
		return nil, err
	}
	var body io.Reader = bytes.NewReader(header)
	if doc != nil {
		body = io.MultiReader(bytes.NewReader(header), doc)
	}
	hreq, err := http.NewRequest(http.MethodPost, b.backendHTTP, body)
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", goipp.ContentType)
	hreq.Header.Set("Accept", goipp.ContentType)
	hresp, err := b.client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer hresp.Body.Close()
	if hresp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("backend HTTP status %s", hresp.Status)
	}
	resp := &goipp.Message{}
	if err := resp.Decode(hresp.Body); err != nil {
		return nil, err
	}
	if goipp.Status(resp.Code) >= 0x0400 {
		return resp, fmt.Errorf("backend IPP status %s", goipp.Status(resp.Code))
	}
	return resp, nil
}

func (b *bridge) queryBackendJob(backendID int) (int, string, error) {
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpGetJobAttributes, ippRequestID())
	req.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	req.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	req.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, b.backendIPP))
	req.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(backendID)))
	req.Operation.Add(stringsAttr("requested-attributes", goipp.TagKeyword, "job-state", "job-state-reasons", "job-state-message"))
	resp, err := b.doBackend(req, nil)
	if err != nil {
		// This CUPS queue removes completed jobs from history immediately.
		// Once a backend job was accepted, client-error-not-found therefore
		// means it has left the active queue and is complete.
		if resp != nil && goipp.Status(resp.Code) == goipp.StatusErrorNotFound {
			return 9, "Job completed and removed from CUPS history.", nil
		}
		return 0, "", err
	}
	return attrInt(resp.Job, "job-state"), attrString(resp.Job, "job-state-message", ""), nil
}

func (b *bridge) cancelBackendJob(backendID int) error {
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpCancelJob, ippRequestID())
	req.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	req.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	req.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, b.backendIPP))
	req.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(backendID)))
	_, err := b.doBackend(req, nil)
	return err
}

func validateDocument(data []byte, format, compression string) goipp.Status {
	if format != "image/urf" && format != "application/pdf" {
		return goipp.StatusErrorDocumentFormatNotSupported
	}
	var reader io.Reader = bytes.NewReader(data)
	if compression == "gzip" {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return goipp.StatusErrorCompressionError
		}
		defer gz.Close()
		reader = gz
	} else if compression != "" && compression != "none" {
		return goipp.StatusErrorCompressionNotSupported
	}
	headerLength := 8
	want := []byte{'U', 'N', 'I', 'R', 'A', 'S', 'T', 0}
	if format == "application/pdf" {
		headerLength = 5
		want = []byte("%PDF-")
	}
	header := make([]byte, headerLength)
	if _, err := io.ReadFull(reader, header); err != nil || !bytes.Equal(header, want) {
		return goipp.StatusErrorDocumentFormatError
	}
	return goipp.StatusOk
}

func (b *bridge) sendDocument(req *goipp.Message, body io.Reader) *goipp.Message {
	id := attrInt(req.Operation, "job-id")
	b.mu.Lock()
	j := b.jobs[id]
	if j != nil {
		j.state = 4
	}
	b.mu.Unlock()
	if j == nil {
		r := goipp.NewResponse(req.Version, goipp.StatusErrorNotFound, req.RequestID)
		opAttrs(r)
		return r
	}
	format := attrString(req.Operation, "document-format", "application/pdf")
	compression := attrString(req.Operation, "compression", "none")
	const maxDocument = 64 << 20
	data, err := ioutil.ReadAll(io.LimitReader(body, maxDocument+1))
	if err != nil || len(data) > maxDocument {
		r := goipp.NewResponse(req.Version, goipp.StatusErrorDevice, req.RequestID)
		opAttrs(r)
		r.Operation.Add(stringsAttr("status-message", goipp.TagText, "Unable to receive document"))
		return r
	}
	log.Printf("job %d accepted %d bytes format=%s compression=%s", id, len(data), format, compression)
	b.mu.Lock()
	if current := b.jobs[id]; current == nil || current.cancelRequested {
		if current != nil {
			current.state = 7
			current.completed = time.Now()
		}
		b.mu.Unlock()
		r := goipp.NewResponse(req.Version, goipp.StatusErrorJobCanceled, req.RequestID)
		opAttrs(r)
		if snap, ok := b.jobSnapshot(id); ok {
			b.addJobAttributes(r, id, snap, nil, true)
		}
		return r
	}
	b.mu.Unlock()
	if status := validateDocument(data, format, compression); status != goipp.StatusOk {
		b.mu.Lock()
		if current := b.jobs[id]; current != nil {
			current.state = 8
			current.completed = time.Now()
		}
		b.mu.Unlock()
		r := goipp.NewResponse(req.Version, status, req.RequestID)
		opAttrs(r)
		if snap, ok := b.jobSnapshot(id); ok {
			b.addJobAttributes(r, id, snap, nil, true)
		}
		log.Printf("job %d rejected invalid %s document", id, format)
		return r
	}
	sum := sha256.Sum256(data)
	docKey := fmt.Sprintf("%s:%s:%x", format, compression, sum)
	b.mu.Lock()
	current := b.jobs[id]
	if canonicalID, exists := b.documents[docKey]; exists {
		if canonical := b.jobs[canonicalID]; canonical != nil && (canonical.completed.IsZero() || time.Since(canonical.completed) < 30*time.Second) {
			current.canonicalID = canonicalID
			current.state = canonical.state
			current.processing = canonical.processing
			current.completed = canonical.completed
			snap := *current
			b.mu.Unlock()
			log.Printf("job %d deduplicated to job %d using document digest", id, canonicalID)
			r := b.ok(req)
			b.addJobAttributes(r, id, snap, nil, true)
			return r
		}
	}
	b.documents[docKey] = id
	current.state = 5
	current.processing = time.Now()
	name := current.name
	attrs := current.attrs.DeepCopy()
	snap := *current
	b.mu.Unlock()
	go func() {
		backend, forwardErr := b.forward(bytes.NewReader(data), format, compression, name, attrs)
		b.mu.Lock()
		current := b.jobs[id]
		if current == nil {
			b.mu.Unlock()
			return
		}
		cancelRequested := current.cancelRequested
		if forwardErr != nil {
			current.state = 8
			current.completed = time.Now()
		} else {
			current.backendID = attrInt(backend.Job, "job-id")
			current.state = 5
		}
		backendID := current.backendID
		b.mu.Unlock()
		if forwardErr != nil {
			log.Printf("job %d backend failure: %v", id, forwardErr)
		} else {
			log.Printf("job %d forwarded as backend job %d (%s)", id, backendID, format)
			if cancelRequested {
				if err := b.cancelBackendJob(backendID); err != nil {
					log.Printf("job %d backend cancel failure: %v", id, err)
				}
				b.mu.Lock()
				current.state = 7
				current.completed = time.Now()
				b.mu.Unlock()
			}
		}
	}()
	r := b.ok(req)
	// RFC 8011 section 4.3.1.2 requires job-uri, job-id, job-state,
	// and job-state-reasons in every successful Send-Document response.
	b.addJobAttributes(r, id, snap, nil, true)
	return r
}

func (b *bridge) printJob(req *goipp.Message, body io.Reader) *goipp.Message {
	id := b.newJobID()
	format := attrString(req.Operation, "document-format", "application/octet-stream")
	compression := attrString(req.Operation, "compression", "none")
	name := attrString(req.Operation, "job-name", "AirPrint Job")
	user := attrString(req.Operation, "requesting-user-name", "mobile")
	backend, err := b.forward(body, format, compression, name, req.Job)
	if err != nil {
		log.Printf("print-job %d backend failure: %v", id, err)
		r := goipp.NewResponse(req.Version, goipp.StatusErrorDevice, req.RequestID)
		opAttrs(r)
		return r
	}
	b.mu.Lock()
	now := time.Now()
	b.jobs[id] = &job{name: name, user: user, attrs: req.Job.DeepCopy(), state: 5, backendID: attrInt(backend.Job, "job-id"), created: now, processing: now}
	snap := *b.jobs[id]
	b.mu.Unlock()
	r := b.ok(req)
	b.addJobAttributes(r, id, snap, nil, true)
	return r
}

func (b *bridge) jobSnapshot(id int) (job, bool) {
	b.mu.Lock()
	j := b.jobs[id]
	if j != nil && j.canonicalID > 0 {
		if canonical := b.jobs[j.canonicalID]; canonical != nil {
			copy := *canonical
			copy.name = j.name
			copy.user = j.user
			b.mu.Unlock()
			return copy, true
		}
	}
	if j != nil {
		copy := *j
		b.mu.Unlock()
		return copy, true
	}
	b.mu.Unlock()
	return job{}, false
}

func (b *bridge) syncJob(id int) {
	b.mu.Lock()
	targetID := id
	if local := b.jobs[id]; local != nil && local.canonicalID > 0 {
		targetID = local.canonicalID
	}
	target := b.jobs[targetID]
	backendID := 0
	if target != nil && target.state != 7 && target.state != 8 && target.state != 9 {
		backendID = target.backendID
	}
	b.mu.Unlock()
	if backendID == 0 {
		return
	}
	state, message, err := b.queryBackendJob(backendID)
	if err != nil {
		log.Printf("job %d backend status query failed: %v", targetID, err)
		return
	}
	b.mu.Lock()
	oldState := 0
	if target = b.jobs[targetID]; target != nil {
		oldState = target.state
		target.state = state
		if state == 7 || state == 8 || state == 9 {
			target.completed = time.Now()
		}
	}
	b.mu.Unlock()
	if oldState != state || message != "" {
		log.Printf("job %d backend state=%d message=%q", targetID, state, message)
	}
}

func (b *bridge) getJob(req *goipp.Message) *goipp.Message {
	id := attrInt(req.Operation, "job-id")
	b.syncJob(id)
	snap, ok := b.jobSnapshot(id)
	if !ok {
		// Jobs are intentionally kept in memory only. After a bridge restart,
		// report an old positive job-id as completed so iOS clears its queue.
		if id > 0 {
			now := time.Now()
			snap = job{name: "AirPrint Job", user: "mobile", state: 9, created: now, processing: now, completed: now}
		} else {
			r := goipp.NewResponse(req.Version, goipp.StatusErrorNotFound, req.RequestID)
			opAttrs(r)
			return r
		}
	}
	r := b.ok(req)
	want, all := requested(req)
	b.addJobAttributes(r, id, snap, want, all)
	return r
}

func (b *bridge) cancelJob(req *goipp.Message) *goipp.Message {
	id := attrInt(req.Operation, "job-id")
	b.mu.Lock()
	j := b.jobs[id]
	if j == nil {
		b.mu.Unlock()
		r := goipp.NewResponse(req.Version, goipp.StatusErrorNotFound, req.RequestID)
		opAttrs(r)
		return r
	}
	target := j
	if j.canonicalID > 0 && b.jobs[j.canonicalID] != nil {
		target = b.jobs[j.canonicalID]
	}
	target.cancelRequested = true
	backendID := target.backendID
	if backendID == 0 {
		target.state = 7
		target.completed = time.Now()
	}
	b.mu.Unlock()
	if backendID > 0 {
		if err := b.cancelBackendJob(backendID); err != nil {
			log.Printf("job %d backend cancel failure: %v", id, err)
		} else {
			b.mu.Lock()
			target.state = 7
			target.completed = time.Now()
			b.mu.Unlock()
		}
	}
	return b.ok(req)
}

func (b *bridge) getJobs(req *goipp.Message) *goipp.Message {
	b.mu.Lock()
	ids := make([]int, 0, len(b.jobs))
	for id, j := range b.jobs {
		if j.canonicalID == 0 {
			ids = append(ids, id)
		}
	}
	b.mu.Unlock()
	sort.Sort(sort.Reverse(sort.IntSlice(ids)))
	for _, id := range ids {
		b.syncJob(id)
	}
	which := attrString(req.Operation, "which-jobs", "not-completed")
	want, all := requested(req)
	r := b.ok(req)
	r.Groups = goipp.Groups{{Tag: goipp.TagOperationGroup, Attrs: r.Operation}}
	for _, id := range ids {
		snap, ok := b.jobSnapshot(id)
		if !ok {
			continue
		}
		completed := snap.state == 7 || snap.state == 8 || snap.state == 9
		if which == "completed" && !completed || which == "not-completed" && completed {
			continue
		}
		tmp := b.ok(req)
		tmp.Job = nil
		b.addJobAttributes(tmp, id, snap, want, all)
		r.Groups.Add(goipp.Group{Tag: goipp.TagJobGroup, Attrs: tmp.Job})
	}
	return r
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/ipp/print") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Brother HL-L2300D AirPrint Bridge\n")
		return
	}
	isPrinterPath := r.URL.Path == "/ipp/print"
	isJobPath := strings.HasPrefix(r.URL.Path, "/ipp/print/jobs/")
	if r.Method != http.MethodPost || (!isPrinterPath && !isJobPath) {
		http.NotFound(w, r)
		return
	}
	var req goipp.Message
	if err := req.Decode(r.Body); err != nil {
		log.Printf("decode request: %v", err)
		http.Error(w, "bad IPP request", http.StatusBadRequest)
		return
	}
	if isJobPath && attrInt(req.Operation, "job-id") == 0 {
		jobID, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/ipp/print/jobs/"))
		if err != nil || jobID < 1 {
			http.Error(w, "bad job URI", http.StatusBadRequest)
			return
		}
		req.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(jobID)))
	}
	op := goipp.Op(req.Code)
	log.Printf("%s request-id=%d from=%s", op, req.RequestID, r.RemoteAddr)
	var resp *goipp.Message
	switch op {
	case goipp.OpGetPrinterAttributes:
		resp = b.getPrinter(&req)
	case goipp.OpValidateJob:
		resp = b.ok(&req)
	case goipp.OpCreateJob:
		resp = b.createJob(&req)
	case goipp.OpSendDocument:
		resp = b.sendDocument(&req, r.Body)
	case goipp.OpPrintJob:
		resp = b.printJob(&req, r.Body)
	case goipp.OpGetJobAttributes:
		resp = b.getJob(&req)
	case goipp.OpGetJobs:
		resp = b.getJobs(&req)
	case goipp.OpCancelJob:
		resp = b.cancelJob(&req)
	case goipp.OpCancelMyJobs, goipp.OpCloseJob:
		resp = b.ok(&req)
	default:
		resp = goipp.NewResponse(req.Version, goipp.StatusErrorOperationNotSupported, req.RequestID)
		opAttrs(resp)
	}
	b.respond(w, resp)
}

func main() {
	listen := flag.String("listen", ":8636", "listen address")
	backendHTTP := flag.String("backend-http", "http://127.0.0.1:631/printers/Brother_HL_L2300D", "backend HTTP URL")
	backendIPP := flag.String("backend-ipp", "ipp://127.0.0.1:631/printers/Brother_HL_L2300D", "backend IPP URI")
	publicURI := flag.String("public-uri", "ipp://rt-n66u-airprint.local:8636/ipp/print", "public printer URI reachable by clients; override for your host")
	flag.Parse()
	if !strings.HasPrefix(*backendHTTP, "http://") && !strings.HasPrefix(*backendHTTP, "https://") {
		log.Fatal("backend-http must use http:// or https://")
	}
	b := &bridge{
		backendHTTP: *backendHTTP,
		backendIPP:  *backendIPP,
		publicURI:   *publicURI,
		jobs:        map[int]*job{},
		documents:   map[string]int{},
		client:      &http.Client{Timeout: 5 * time.Minute},
		startTime:   time.Now(),
	}
	b.nextID = 100
	log.Printf("AirPrint bridge listening on %s; backend %s", *listen, *backendIPP)
	log.Fatal(http.ListenAndServe(*listen, b))
}
