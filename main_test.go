package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/OpenPrinting/goipp"
)

type fakeBackend struct {
	mu        sync.Mutex
	prints    int
	cancels   int
	state     int
	nextJobID int
	removed   bool
}

func (f *fakeBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req goipp.Message
	if err := req.Decode(r.Body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp := goipp.NewResponse(req.Version, goipp.StatusOk, req.RequestID)
	opAttrs(resp)
	f.mu.Lock()
	switch goipp.Op(req.Code) {
	case goipp.OpPrintJob:
		_, _ = io.Copy(&bytes.Buffer{}, r.Body)
		f.prints++
		f.nextJobID++
		if f.state == 0 {
			f.state = 5
		}
		resp.Job.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(f.nextJobID)))
	case goipp.OpGetJobAttributes:
		if f.removed {
			resp = goipp.NewResponse(req.Version, goipp.StatusErrorNotFound, req.RequestID)
			opAttrs(resp)
		} else {
			resp.Job.Add(goipp.MakeAttribute("job-state", goipp.TagEnum, goipp.Integer(f.state)))
			resp.Job.Add(stringsAttr("job-state-reasons", goipp.TagKeyword, jobStateReason(f.state, false)))
		}
	case goipp.OpCancelJob:
		f.cancels++
		f.state = 7
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", goipp.ContentType)
	_ = resp.Encode(w)
}

func (f *fakeBackend) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prints, f.cancels
}

func (f *fakeBackend) setState(state int) {
	f.mu.Lock()
	f.state = state
	f.mu.Unlock()
}

func (f *fakeBackend) setRemoved() {
	f.mu.Lock()
	f.removed = true
	f.mu.Unlock()
}

func newTestBridge(backendURL string) *bridge {
	now := time.Now()
	return &bridge{
		backendHTTP: backendURL,
		backendIPP:  "ipp://backend.test/printers/brother",
		publicURI:   "ipp://printer.test/ipp/print",
		jobs:        map[int]*job{},
		documents:   map[string]int{},
		client:      &http.Client{Timeout: 5 * time.Second},
		startTime:   now,
		nextID:      100,
	}
}

func ippCall(t *testing.T, url string, req *goipp.Message, document []byte) *goipp.Message {
	t.Helper()
	header, err := req.EncodeBytes()
	if err != nil {
		t.Fatal(err)
	}
	body := io.Reader(bytes.NewReader(header))
	if document != nil {
		body = io.MultiReader(bytes.NewReader(header), bytes.NewReader(document))
	}
	hreq, err := http.NewRequest(http.MethodPost, url+"/ipp/print", body)
	if err != nil {
		t.Fatal(err)
	}
	hreq.Header.Set("Content-Type", goipp.ContentType)
	hresp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		t.Fatal(err)
	}
	defer hresp.Body.Close()
	resp := &goipp.Message{}
	if err := resp.Decode(hresp.Body); err != nil {
		t.Fatal(err)
	}
	return resp
}

func createJobRequest(id uint32, name string) *goipp.Message {
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpCreateJob, id)
	req.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	req.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	req.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, "ipp://printer.test/ipp/print"))
	req.Operation.Add(stringsAttr("requesting-user-name", goipp.TagName, "mobile"))
	req.Operation.Add(stringsAttr("job-name", goipp.TagName, name))
	return req
}

func sendDocumentRequest(id uint32, jobID int) *goipp.Message {
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpSendDocument, id)
	req.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	req.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	req.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, "ipp://printer.test/ipp/print"))
	req.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(jobID)))
	req.Operation.Add(stringsAttr("document-format", goipp.TagMimeType, "image/urf"))
	req.Operation.Add(stringsAttr("compression", goipp.TagKeyword, "gzip"))
	req.Operation.Add(goipp.MakeAttribute("last-document", goipp.TagBoolean, goipp.Boolean(true)))
	return req
}

func urfDocument(t *testing.T, payload string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	if _, err := gz.Write(append([]byte{'U', 'N', 'I', 'R', 'A', 'S', 'T', 0}, []byte(payload)...)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func pdfDocument(t *testing.T, payload string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	if _, err := gz.Write([]byte("%PDF-1.4\n" + payload)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestAcceptsGzipPDF(t *testing.T) {
	if status := validateDocument(pdfDocument(t, "test"), "application/pdf", "gzip"); status != goipp.StatusOk {
		t.Fatalf("gzip PDF rejected: %s", status)
	}
	if status := validateDocument([]byte("not a pdf"), "application/pdf", "none"); status != goipp.StatusErrorDocumentFormatError {
		t.Fatalf("invalid PDF status=%s", status)
	}
}

func TestMediaMarginsMatchBrlaserPPD(t *testing.T) {
	for _, col := range []goipp.Collection{
		mediaCol("iso_a4_210x297mm", 21000, 29700, "main", "stationery"),
		mediaCol("iso_a5_148x210mm", 14800, 21000, "main", "stationery"),
		mediaCol("na_letter_8.5x11in", 21590, 27940, "main", "stationery"),
	} {
		attrs := goipp.Attributes(col)
		if bottom := attrInt(attrs, "media-bottom-margin"); bottom != 282 {
			t.Fatalf("bottom margin=%d", bottom)
		}
		if left := attrInt(attrs, "media-left-margin"); left != 282 {
			t.Fatalf("left margin=%d", left)
		}
		if right := attrInt(attrs, "media-right-margin"); right != 282 {
			t.Fatalf("right margin=%d", right)
		}
		if top := attrInt(attrs, "media-top-margin"); top != 564 {
			t.Fatalf("top margin=%d", top)
		}
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not satisfied")
}

func TestSendDocumentResponseDedupStatusAndCancel(t *testing.T) {
	backend := &fakeBackend{state: 5, nextJobID: 40}
	backendServer := httptest.NewServer(backend)
	defer backendServer.Close()
	b := newTestBridge(backendServer.URL)
	server := httptest.NewServer(b)
	defer server.Close()
	document := urfDocument(t, "three pages")

	created := ippCall(t, server.URL, createJobRequest(1, "iPhone job"), nil)
	jobID := attrInt(created.Job, "job-id")
	if jobID == 0 || attrInt(created.Job, "job-state") != 4 {
		t.Fatalf("bad Create-Job response: id=%d state=%d", jobID, attrInt(created.Job, "job-state"))
	}
	sent := ippCall(t, server.URL, sendDocumentRequest(2, jobID), document)
	for _, required := range []string{"job-uri", "job-id", "job-state", "job-state-reasons"} {
		if attrString(sent.Job, required, "") == "" && required != "job-id" && required != "job-state" {
			t.Errorf("Send-Document response lacks %s", required)
		}
	}
	if attrInt(sent.Job, "job-id") != jobID || attrInt(sent.Job, "job-state") != 5 {
		t.Fatalf("bad Send-Document job snapshot: id=%d state=%d", attrInt(sent.Job, "job-id"), attrInt(sent.Job, "job-state"))
	}
	waitFor(t, func() bool { prints, _ := backend.counts(); return prints == 1 })

	createdRetry := ippCall(t, server.URL, createJobRequest(3, "iPhone job"), nil)
	retryID := attrInt(createdRetry.Job, "job-id")
	_ = ippCall(t, server.URL, sendDocumentRequest(4, retryID), document)
	time.Sleep(50 * time.Millisecond)
	if prints, _ := backend.counts(); prints != 1 {
		t.Fatalf("duplicate reached backend: prints=%d", prints)
	}

	backend.setRemoved()
	get := goipp.NewRequest(goipp.DefaultVersion, goipp.OpGetJobAttributes, 5)
	get.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	get.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	get.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, "ipp://printer.test/ipp/print"))
	get.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(jobID)))
	getResp := ippCall(t, server.URL, get, nil)
	if state := attrInt(getResp.Job, "job-state"); state != 9 {
		t.Fatalf("backend completion not reflected: state=%d", state)
	}

	created2 := ippCall(t, server.URL, createJobRequest(6, "cancel me"), nil)
	jobID2 := attrInt(created2.Job, "job-id")
	_ = ippCall(t, server.URL, sendDocumentRequest(7, jobID2), urfDocument(t, "different"))
	waitFor(t, func() bool { prints, _ := backend.counts(); return prints == 2 })
	cancel := goipp.NewRequest(goipp.DefaultVersion, goipp.OpCancelJob, 8)
	cancel.Operation.Add(stringsAttr("attributes-charset", goipp.TagCharset, "utf-8"))
	cancel.Operation.Add(stringsAttr("attributes-natural-language", goipp.TagLanguage, "en"))
	cancel.Operation.Add(stringsAttr("printer-uri", goipp.TagURI, "ipp://printer.test/ipp/print"))
	cancel.Operation.Add(goipp.MakeAttribute("job-id", goipp.TagInteger, goipp.Integer(jobID2)))
	_ = ippCall(t, server.URL, cancel, nil)
	waitFor(t, func() bool { _, cancels := backend.counts(); return cancels == 1 })
}

func TestRejectsTruncatedURFWithoutForwarding(t *testing.T) {
	backend := &fakeBackend{state: 5}
	backendServer := httptest.NewServer(backend)
	defer backendServer.Close()
	b := newTestBridge(backendServer.URL)
	server := httptest.NewServer(b)
	defer server.Close()
	created := ippCall(t, server.URL, createJobRequest(10, "truncated"), nil)
	resp := ippCall(t, server.URL, sendDocumentRequest(11, attrInt(created.Job, "job-id")), []byte("twenty broken bytes!!"))
	if goipp.Status(resp.Code) != goipp.StatusErrorCompressionError {
		t.Fatalf("unexpected status: %s", goipp.Status(resp.Code))
	}
	if prints, _ := backend.counts(); prints != 0 {
		t.Fatalf("truncated data reached backend: prints=%d", prints)
	}
}

func TestBackendRequestIDsArePositive(t *testing.T) {
	for i := 0; i < 1000; i++ {
		id := ippRequestID()
		if id == 0 || id > 0x7fffffff {
			t.Fatalf("invalid request-id %d", id)
		}
	}
}
