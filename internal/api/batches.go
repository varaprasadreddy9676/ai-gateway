package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Durable asynchronous batches: every item is a stored row, so a restart loses nothing. Items that
// finished stay finished (their response is stored); only items that were in flight when a worker
// died are re-run, after their lease expires. Each item runs through the normal chat path, so
// routing policy, budget reservation, structured-output validation and usage accounting apply per
// item, and the batch id is the correlation id for aggregation.

var batchItemIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:\-]{1,128}$`)

const (
	batchLease       = 60 * time.Second
	batchMaxAttempts = 3
)

type batchItemIn struct {
	ID   string          `json:"id"`
	Body json.RawMessage `json:"body"`
}

type batchCreate struct {
	Profile     string        `json:"profile"`
	Endpoint    string        `json:"endpoint"`
	Items       []batchItemIn `json:"items"`
	Parallelism int           `json:"parallelism"`
	ExpiresIn   int           `json:"expires_in_seconds"`
}

func batchMaxItems() int { return int(envInt64Value("GW_BATCH_MAX_ITEMS", 10000)) }
func batchRetention() time.Duration {
	return time.Duration(envInt64Value("GW_BATCH_RETENTION_SECONDS", 72*3600)) * time.Second
}
func batchMaxParallelism() int { return int(envInt64Value("GW_BATCH_MAX_PARALLELISM", 8)) }

func (s *Server) createBatch(w http.ResponseWriter, r *http.Request) {
	r = withBodyLimit(r, responsesBodyLimit())
	var in batchCreate
	if !decode(w, r, &in) {
		return
	}
	if in.Endpoint == "" {
		in.Endpoint = "chat"
	}
	if in.Endpoint != "chat" {
		fail(w, r, 400, "unsupported_parameter", "only the chat endpoint is supported in batches", map[string]string{"field": "endpoint"})
		return
	}
	if in.Profile == "" {
		fail(w, r, 400, "invalid_request", "profile is required", map[string]string{"field": "profile"})
		return
	}
	if n := len(in.Items); n == 0 || n > batchMaxItems() {
		fail(w, r, 400, "invalid_request", fmt.Sprintf("a batch holds 1 to %d items", batchMaxItems()), map[string]string{"field": "items"})
		return
	}
	par := in.Parallelism
	if par <= 0 {
		par = 4
	}
	if par > batchMaxParallelism() {
		par = batchMaxParallelism()
	}
	ttl := batchRetention()
	if in.ExpiresIn > 0 && time.Duration(in.ExpiresIn)*time.Second < ttl {
		ttl = time.Duration(in.ExpiresIn) * time.Second
	}
	seen := make(map[string]bool, len(in.Items))
	for i := range in.Items {
		it := &in.Items[i]
		if it.ID == "" {
			it.ID = "item-" + strconv.Itoa(i)
		}
		field := fmt.Sprintf("items[%d]", i)
		if !batchItemIDPattern.MatchString(it.ID) || seen[it.ID] {
			fail(w, r, 400, "invalid_request", "item ids must be unique and 1-128 characters of letters, digits, '.', '_', ':' or '-'", map[string]string{"field": field + ".id"})
			return
		}
		seen[it.ID] = true
		var probe chatRequest
		if err := json.Unmarshal(it.Body, &probe); err != nil || len(probe.Messages) == 0 || probe.Stream {
			fail(w, r, 400, "invalid_request", "each item body must be a non-streaming chat request with messages", map[string]string{"field": field + ".body"})
			return
		}
	}
	// The profile must be usable by this application before anything is stored.
	usable, err := s.Store.ListUsableProfiles(r.Context(), appID(r))
	if err != nil {
		internalError(w, r)
		return
	}
	found := false
	for _, p := range usable {
		found = found || p == in.Profile
	}
	if !found {
		fail(w, r, 404, "not_found", "profile not found for this application", nil)
		return
	}
	id := "batch_" + randomID()
	tx, err := s.Store.DB.Begin(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `INSERT INTO batches(id,application_id,profile,endpoint,parallelism,correlation_id,expires_at) VALUES($1,$2,$3,'chat',$4,$1,now()+$5::interval)`, id, appID(r), in.Profile, par, fmt.Sprintf("%d seconds", int(ttl.Seconds()))); err != nil {
		internalError(w, r)
		return
	}
	b := &pgx.Batch{}
	for i, it := range in.Items {
		b.Queue(`INSERT INTO batch_items(batch_id,seq,item_id,request) VALUES($1,$2,$3,$4)`, id, i, it.ID, []byte(it.Body))
	}
	res := tx.SendBatch(r.Context(), b)
	for range in.Items {
		if _, err = res.Exec(); err != nil {
			res.Close()
			internalError(w, r)
			return
		}
	}
	res.Close()
	if err = tx.Commit(r.Context()); err != nil {
		internalError(w, r)
		return
	}
	s.recordBatchEvent(r.Context(), id, "batch_created", "")
	s.writeBatch(w, r, id, http.StatusAccepted)
}

func (s *Server) recordBatchEvent(ctx context.Context, batch, typ, item string) {
	_, _ = s.Store.DB.Exec(ctx, `INSERT INTO batch_events(batch_id,type,item_id) VALUES($1,$2,NULLIF($3,''))`, batch, typ, item)
}

func (s *Server) writeBatch(w http.ResponseWriter, r *http.Request, id string, status int) {
	var b struct {
		Profile, Status                            string
		Parallelism                                int
		Created, Expires                           time.Time
		Completed                                  *time.Time
		Total, Queued, Running, Ok, Failed, Cancel int64
		In, Out                                    int64
	}
	err := s.Store.DB.QueryRow(r.Context(), `SELECT b.profile,b.status,b.parallelism,b.created_at,b.expires_at,b.completed_at,
		count(i.*),count(*) FILTER (WHERE i.status='queued'),count(*) FILTER (WHERE i.status='running'),count(*) FILTER (WHERE i.status='succeeded'),
		count(*) FILTER (WHERE i.status='failed'),count(*) FILTER (WHERE i.status='cancelled'),COALESCE(sum(i.input_tokens),0),COALESCE(sum(i.output_tokens),0)
		FROM batches b LEFT JOIN batch_items i ON i.batch_id=b.id WHERE b.id=$1 AND b.application_id=$2 GROUP BY b.id`, id, appID(r)).
		Scan(&b.Profile, &b.Status, &b.Parallelism, &b.Created, &b.Expires, &b.Completed, &b.Total, &b.Queued, &b.Running, &b.Ok, &b.Failed, &b.Cancel, &b.In, &b.Out)
	if err != nil {
		fail(w, r, 404, "not_found", "batch not found", nil)
		return
	}
	writeJSON(w, status, map[string]any{
		"id": id, "object": "batch", "profile": b.Profile, "status": b.Status, "parallelism": b.Parallelism,
		"created_at": b.Created, "expires_at": b.Expires, "completed_at": b.Completed, "correlation_id": id,
		"counts": map[string]int64{"total": b.Total, "queued": b.Queued, "running": b.Running, "succeeded": b.Ok, "failed": b.Failed, "cancelled": b.Cancel},
		"usage":  map[string]int64{"input_tokens": b.In, "output_tokens": b.Out},
	})
}

func (s *Server) getBatch(w http.ResponseWriter, r *http.Request) {
	s.writeBatch(w, r, chi.URLParam(r, "id"), 200)
}

// ownedBatch loads the batch for this application or writes the 404/410.
func (s *Server) ownedBatch(w http.ResponseWriter, r *http.Request) (status string, ok bool) {
	var expires time.Time
	err := s.Store.DB.QueryRow(r.Context(), `SELECT status,expires_at FROM batches WHERE id=$1 AND application_id=$2`, chi.URLParam(r, "id"), appID(r)).Scan(&status, &expires)
	if err != nil {
		fail(w, r, 404, "not_found", "batch not found", nil)
		return "", false
	}
	return status, true
}

func (s *Server) listBatchItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ownedBatch(w, r); !ok {
		return
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT seq,item_id,status,attempts,error,input_tokens,output_tokens FROM batch_items WHERE batch_id=$1 AND seq>=$2 AND ($3='' OR status=$3) ORDER BY seq LIMIT $4`,
		chi.URLParam(r, "id"), after, r.URL.Query().Get("status"), limit)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	next := -1
	for rows.Next() {
		var seq, attempts int
		var id, status string
		var errJSON []byte
		var in, out int64
		if rows.Scan(&seq, &id, &status, &attempts, &errJSON, &in, &out) != nil {
			internalError(w, r)
			return
		}
		item := map[string]any{"id": id, "status": status, "attempts": attempts, "input_tokens": in, "output_tokens": out}
		if len(errJSON) > 0 {
			item["error"] = json.RawMessage(errJSON)
		}
		items = append(items, item)
		next = seq + 1
	}
	body := map[string]any{"object": "list", "data": items}
	if len(items) == limit {
		body["next_after"] = next
	}
	writeJSON(w, 200, body)
}

// batchResults streams finished items as NDJSON in submission order, whatever order they finished in.
func (s *Server) batchResults(w http.ResponseWriter, r *http.Request) {
	status, ok := s.ownedBatch(w, r)
	if !ok {
		return
	}
	if status == "expired" {
		fail(w, r, 410, "batch_expired", "the results of this batch have expired and were deleted", nil)
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT item_id,status,response,error FROM batch_items WHERE batch_id=$1 AND status IN ('succeeded','failed','cancelled') ORDER BY seq`, chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	enc := json.NewEncoder(w)
	for rows.Next() {
		var id, st string
		var resp, errJSON []byte
		if rows.Scan(&id, &st, &resp, &errJSON) != nil {
			return
		}
		line := map[string]any{"id": id, "status": st}
		if len(resp) > 0 {
			line["response"] = json.RawMessage(resp)
		}
		if len(errJSON) > 0 {
			line["error"] = json.RawMessage(errJSON)
		}
		_ = enc.Encode(line)
	}
}

// batchEvents is a resumable cursor: ids only grow, so a client that saw event N asks for after=N.
func (s *Server) batchEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ownedBatch(w, r); !ok {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,type,COALESCE(item_id,''),at FROM batch_events WHERE batch_id=$1 AND id>$2 ORDER BY id LIMIT 500`, chi.URLParam(r, "id"), after)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	events := []map[string]any{}
	cursor := after
	for rows.Next() {
		var id int64
		var typ, item string
		var at time.Time
		if rows.Scan(&id, &typ, &item, &at) != nil {
			internalError(w, r)
			return
		}
		e := map[string]any{"cursor": id, "type": typ, "at": at}
		if item != "" {
			e["item_id"] = item
		}
		events = append(events, e)
		cursor = id
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": events, "cursor": cursor})
}

func (s *Server) cancelBatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ownedBatch(w, r); !ok {
		return
	}
	id := chi.URLParam(r, "id")
	ctx := r.Context()
	// Pending items are cancelled now. Items running on a worker are cancelled by that worker when
	// its heartbeat sees the flag; whatever they produce afterwards is discarded.
	_, _ = s.Store.DB.Exec(ctx, `UPDATE batch_items SET status='cancelled',request=NULL,finished_at=now() WHERE batch_id=$1 AND status='queued'`, id)
	_, _ = s.Store.DB.Exec(ctx, `UPDATE batch_items SET status='cancelled',request=NULL,response=NULL,finished_at=now() WHERE batch_id=$1 AND status='running'`, id)
	_, _ = s.Store.DB.Exec(ctx, `UPDATE batches SET cancel_requested=true,status=CASE WHEN status='running' THEN 'cancelled' ELSE status END,completed_at=COALESCE(completed_at,now()) WHERE id=$1 AND status IN ('running','cancelling')`, id)
	s.batchRunner().cancelLocal(id)
	s.recordBatchEvent(ctx, id, "batch_cancelled", "")
	s.writeBatch(w, r, id, 200)
}

// retryBatchItems re-queues failed items (all, or those named in item_ids) of a finished batch.
func (s *Server) retryBatchItems(w http.ResponseWriter, r *http.Request) {
	status, ok := s.ownedBatch(w, r)
	if !ok {
		return
	}
	var in struct {
		ItemIDs []string `json:"item_ids"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if status == "cancelled" || status == "expired" {
		fail(w, r, 409, "batch_not_retryable", "a "+status+" batch cannot be retried", nil)
		return
	}
	id := chi.URLParam(r, "id")
	tag, err := s.Store.DB.Exec(r.Context(), `UPDATE batch_items SET status='queued',error=NULL,response=NULL,attempts=0,finished_at=NULL,lease_until=NULL
		WHERE batch_id=$1 AND status='failed' AND request IS NOT NULL AND (cardinality($2::text[])=0 OR item_id=ANY($2))`, id, in.ItemIDs)
	if err != nil {
		internalError(w, r)
		return
	}
	if tag.RowsAffected() > 0 {
		_, _ = s.Store.DB.Exec(r.Context(), `UPDATE batches SET status='running',completed_at=NULL WHERE id=$1 AND status='completed'`, id)
		s.recordBatchEvent(r.Context(), id, "items_retried", "")
	}
	s.writeBatch(w, r, id, 200)
}

// ---- execution ----

type batchRunner struct {
	s       *Server
	mu      sync.Mutex
	cancels map[string]context.CancelFunc // "batch/seq" -> cancel for locally running items
}

var runners sync.Map // *Server -> *batchRunner

func (s *Server) batchRunner() *batchRunner {
	v, _ := runners.LoadOrStore(s, &batchRunner{s: s, cancels: map[string]context.CancelFunc{}})
	return v.(*batchRunner)
}

// RunBatches processes batch items until ctx ends. Several replicas may run it: claiming uses
// FOR UPDATE SKIP LOCKED and a lease.
func (s *Server) RunBatches(ctx context.Context) {
	workers := int(envInt64Value("GW_BATCH_WORKERS", 4))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.batchRunner().maintain(ctx)
		for {
			select {
			case sem <- struct{}{}:
			default:
				goto wait
			}
			item, ok := s.batchRunner().claim(ctx)
			if !ok {
				<-sem
				break
			}
			wg.Add(1)
			go func() {
				defer func() { <-sem; wg.Done() }()
				s.batchRunner().execute(ctx, item)
			}()
		}
	wait:
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-tick.C:
		}
	}
}

type claimedItem struct {
	batch, app, profile, id string
	seq                     int
	request                 []byte
}

// maintain reclaims items whose worker died, completes finished batches and expires old ones.
func (br *batchRunner) maintain(ctx context.Context) {
	db := br.s.Store.DB
	_, _ = db.Exec(ctx, `UPDATE batch_items SET status='failed',request=request,error='{"type":"worker_lost","message":"the worker running this item stopped repeatedly"}',lease_until=NULL,finished_at=now()
		WHERE status='running' AND lease_until<now() AND attempts>=$1`, batchMaxAttempts)
	_, _ = db.Exec(ctx, `UPDATE batch_items SET status='queued',lease_until=NULL WHERE status='running' AND lease_until<now()`)
	rows, err := db.Query(ctx, `UPDATE batches b SET status='completed',completed_at=now() WHERE b.status='running'
		AND NOT EXISTS(SELECT 1 FROM batch_items i WHERE i.batch_id=b.id AND i.status IN ('queued','running')) RETURNING b.id`)
	if err == nil {
		var done []string
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			done = append(done, id)
		}
		rows.Close()
		for _, id := range done {
			br.s.recordBatchEvent(ctx, id, "batch_completed", "")
		}
	}
	_, _ = db.Exec(ctx, `UPDATE batch_items SET request=NULL,response=NULL WHERE batch_id IN (SELECT id FROM batches WHERE expires_at<now() AND status<>'expired')`)
	_, _ = db.Exec(ctx, `UPDATE batches SET status='expired' WHERE expires_at<now() AND status<>'expired'`)
}

func (br *batchRunner) claim(ctx context.Context) (claimedItem, bool) {
	var c claimedItem
	err := br.s.Store.DB.QueryRow(ctx, `WITH pick AS (
		SELECT i.batch_id,i.seq FROM batch_items i JOIN batches b ON b.id=i.batch_id
		 WHERE i.status='queued' AND b.status='running' AND b.expires_at>now()
		   AND (SELECT count(*) FROM batch_items r WHERE r.batch_id=i.batch_id AND r.status='running')<b.parallelism
		 ORDER BY b.created_at,i.seq LIMIT 1 FOR UPDATE OF i SKIP LOCKED)
		UPDATE batch_items i SET status='running',attempts=attempts+1,lease_until=now()+$1::interval
		  FROM pick, batches b WHERE i.batch_id=pick.batch_id AND i.seq=pick.seq AND b.id=i.batch_id
		RETURNING i.batch_id,b.application_id,b.profile,i.item_id,i.seq,i.request`, fmt.Sprintf("%d seconds", int(batchLease.Seconds()))).
		Scan(&c.batch, &c.app, &c.profile, &c.id, &c.seq, &c.request)
	return c, err == nil
}

func (br *batchRunner) execute(parent context.Context, c claimedItem) {
	key := c.batch + "/" + strconv.Itoa(c.seq)
	ctx, cancel := context.WithCancel(parent)
	br.mu.Lock()
	br.cancels[key] = cancel
	br.mu.Unlock()
	defer func() { cancel(); br.mu.Lock(); delete(br.cancels, key); br.mu.Unlock() }()
	db := br.s.Store.DB

	// Heartbeat: extend the lease, and stop if the item was cancelled (possibly by another replica).
	go func() {
		t := time.NewTicker(batchLease / 3)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				tag, err := db.Exec(ctx, `UPDATE batch_items SET lease_until=now()+$3::interval WHERE batch_id=$1 AND seq=$2 AND status='running'`, c.batch, c.seq, fmt.Sprintf("%d seconds", int(batchLease.Seconds())))
				if err == nil && tag.RowsAffected() == 0 {
					cancel()
					return
				}
			}
		}
	}()

	var body map[string]json.RawMessage
	if json.Unmarshal(c.request, &body) != nil {
		br.finish(parent, c, 400, []byte(`{"error":{"type":"invalid_request","message":"stored request is unreadable"}}`))
		return
	}
	body["model"], _ = json.Marshal(c.profile)
	body["stream"] = json.RawMessage("false")
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", io.NopCloser(bytes.NewReader(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", c.batch)
	req = req.WithContext(context.WithValue(context.WithValue(req.Context(), appContextKey{}, c.app), correlationKey{}, c.batch))
	rec := newBufferedResponse()
	br.s.chatCompletions(rec, req)
	if ctx.Err() != nil && parent.Err() != nil {
		return // shutting down: the lease expires and another worker re-runs this item
	}
	br.finish(parent, c, rec.status, rec.body.Bytes())
}

func (br *batchRunner) finish(ctx context.Context, c claimedItem, status int, body []byte) {
	db := br.s.Store.DB
	if status == http.StatusOK {
		var parsed struct {
			Usage *chatUsage `json:"usage"`
		}
		_ = json.Unmarshal(body, &parsed)
		var in, out int64
		if parsed.Usage != nil {
			in, out = int64(parsed.Usage.PromptTokens), int64(parsed.Usage.CompletionTokens)
		}
		tag, err := db.Exec(ctx, `UPDATE batch_items SET status='succeeded',response=$3,error=NULL,input_tokens=$4,output_tokens=$5,lease_until=NULL,finished_at=now() WHERE batch_id=$1 AND seq=$2 AND status='running'`, c.batch, c.seq, body, in, out)
		if err == nil && tag.RowsAffected() > 0 {
			br.s.recordBatchEvent(ctx, c.batch, "item_succeeded", c.id)
		}
		return
	}
	errBody := body
	if !json.Valid(errBody) {
		errBody, _ = json.Marshal(map[string]any{"error": map[string]any{"type": "upstream_error", "message": "request failed", "status": status}})
	}
	var parsed struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(errBody, &parsed) == nil && len(parsed.Error) > 0 {
		errBody = parsed.Error
	}
	tag, err := db.Exec(ctx, `UPDATE batch_items SET status='failed',error=$3,lease_until=NULL,finished_at=now() WHERE batch_id=$1 AND seq=$2 AND status='running'`, c.batch, c.seq, errBody)
	if err != nil {
		slog.Warn("batch item finish", "error", err)
		return
	}
	if tag.RowsAffected() > 0 {
		br.s.recordBatchEvent(ctx, c.batch, "item_failed", c.id)
	}
}

// cancelLocal stops items of this batch that are running in this process.
func (br *batchRunner) cancelLocal(batch string) {
	br.mu.Lock()
	defer br.mu.Unlock()
	for k, c := range br.cancels {
		if len(k) > len(batch) && k[:len(batch)+1] == batch+"/" {
			c()
		}
	}
}
