package workspace

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"ai-crm/backend/internal/identity"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestDashboardDateRanges(t *testing.T) {
	for _, tc := range []struct {
		zone, start, end string
		want             []string
	}{
		{"America/New_York", "2025-03-09", "2025-03-09", []string{"2025-03-09T05:00:00Z/2025-03-10T04:00:00Z"}},
		{"America/New_York", "2025-11-02", "2025-11-02", []string{"2025-11-02T04:00:00Z/2025-11-03T05:00:00Z"}},
		{"America/Sao_Paulo", "2018-11-04", "", []string{"2018-11-04T03:00:00Z/"}},
		{"America/Havana", "2025-11-02", "", []string{"2025-11-02T04:00:00Z/"}},
		{"Pacific/Apia", "2011-12-30", "", []string{"2011-12-30T10:00:00Z/"}},
		{"Pacific/Apia", "", "2011-12-30", []string{"/2011-12-30T10:00:00Z"}},
		{"Pacific/Apia", "2011-12-30", "2011-12-30", []string{}},
		{"America/New_York", "1990-01-01", "2400-12-30", []string{"1990-01-01T05:00:00Z/2400-12-31T05:00:00Z"}},
		{"", "2025-03-09", "2025-03-09", []string{"2025-03-09T00:00:00Z/2025-03-10T00:00:00Z"}},
		{"America/Goose_Bay", "2009-10-31", "2009-10-31", []string{
			"2009-10-31T03:00:00Z/2009-11-01T03:00:00Z", "2009-11-01T03:01:00Z/2009-11-01T04:00:00Z"}},
		{"America/Goose_Bay", "2009-11-01", "2009-11-01", []string{
			"2009-11-01T03:00:00Z/2009-11-01T03:01:00Z", "2009-11-01T04:00:00Z/2009-11-02T04:00:00Z"}},
		{"America/Goose_Bay", "2009-11-01", "", []string{
			"2009-11-01T03:00:00Z/2009-11-01T03:01:00Z", "2009-11-01T04:00:00Z/"}},
		{"America/Goose_Bay", "", "2009-10-31", []string{
			"/2009-11-01T03:00:00Z", "2009-11-01T03:01:00Z/2009-11-01T04:00:00Z"}},
		{"America/Goose_Bay", "", "", nil},
	} {
		t.Run(tc.zone+"/"+tc.start+"/"+tc.end, func(t *testing.T) {
			query := url.Values{"timeZone": {tc.zone}, "start": {tc.start}, "end": {tc.end}}
			filters, err := parseDashboardFilters(query, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			format := func(value any) string {
				if instant, ok := value.(time.Time); ok {
					return instant.Format(time.RFC3339)
				}
				return ""
			}
			var got []string
			for _, interval := range filters.dates {
				got = append(got, format(interval["$gte"])+"/"+format(interval["$lt"]))
			}
			if !slices.Equal(got, tc.want) || (filters.dates == nil) != (tc.want == nil) {
				t.Fatalf("ranges = %#v, want %#v", filters.dates, tc.want)
			}
		})
	}
}

func TestManagerDashboard(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_TEST_URI to run with a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := conn.Database("dashboard_test_" + id())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		if err := db.Drop(cleanup); err != nil {
			t.Error(err)
		}
		_ = conn.Disconnect(cleanup)
	})
	if err := EnsureIndexes(ctx, db); err != nil {
		t.Fatal(err)
	}

	const agency, clientID = "agency", "client"
	mux := http.NewServeMux()
	Register(func(pattern string, handler func(http.ResponseWriter, *http.Request, actor)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			a := actor{AgencyID: agency, Role: "manager", Active: true}
			if r.Header.Get("Test-Actor") == "contributor" {
				a.Role = "contributor"
			}
			handler(w, r, a)
		})
	}, &identity.Store{Client: conn, Database: db}, nil)
	request := func(t *testing.T, suffix, role string, query url.Values, wantStatus int, into any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/staff/dashboard"+suffix+"?"+query.Encode(), nil).WithContext(ctx)
		r.Header.Set("Test-Actor", role)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != wantStatus {
			t.Fatalf("%s: status = %d, want %d: %s", r.URL, w.Code, wantStatus, w.Body)
		}
		if into != nil {
			if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
	}
	insert := func(collection string, record any) {
		t.Helper()
		if _, err := db.Collection(collection).InsertOne(ctx, record); err != nil {
			t.Fatal(err)
		}
	}

	start := time.Date(2025, time.March, 9, 5, 0, 0, 0, time.UTC)
	end := start.Add(23 * time.Hour)
	before, last := start.Add(-time.Millisecond), end.Add(-time.Millisecond)
	future := time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)
	addTask := func(tenant, client, status string, dueAt, completedAt *time.Time) string {
		record := task{ID: id(), AgencyID: tenant, ClientID: client, Title: status, Status: status, DueAt: dueAt, CompletedAt: completedAt}
		insert("tasks", record)
		return record.ID
	}
	taskStart := addTask(agency, clientID, "todo", &start, nil)
	taskLast := addTask(agency, clientID, "todo", &last, nil)
	taskEnd := addTask(agency, clientID, "in_progress", &end, nil)
	taskBefore := addTask(agency, clientID, "done", &before, &start)
	taskUndated := addTask(agency, clientID, "backlog", nil, nil)
	addTask(agency, "other-client", "todo", &start, nil)
	addTask("other-agency", clientID, "todo", &start, nil)

	addPiece := func(tenant, client, stage, shared string, approvalDue, publishDue time.Time, approved, published *time.Time) string {
		record := content{
			ID: id(), AgencyID: tenant, ClientID: client, Stage: stage, Creative: Creative{Title: stage},
			ApprovalDueAt: approvalDue, PublishingDueAt: publishDue, ApprovedAt: approved, PublishedAt: published,
			ApprovalVersionID: shared, SubmittedVersionID: "newer-unshared-draft",
		}
		insert("content", record)
		return record.ID
	}
	equality := addPiece(agency, clientID, "draft", "shared", start, last, &start, &last)
	late := addPiece(agency, clientID, "scheduled", "shared", before, before, &start, &start)
	unshared := addPiece(agency, clientID, "published", "", last, last, &last, nil)
	reopened := addPiece(agency, clientID, "approved", "replacement", last, future, nil, nil)
	addPiece(agency, "other-client", "draft", "shared", start, start, &start, &start)
	addPiece("other-agency", clientID, "draft", "shared", start, start, &start, &start)

	type summary struct {
		AsOf        time.Time      `json:"asOf"`
		Tasks       map[string]int `json:"tasks"`
		Approval    map[string]int `json:"approval"`
		Publication map[string]int `json:"publication"`
	}
	period := url.Values{"clientId": {clientID}, "start": {"2025-03-09"}, "end": {"2025-03-09"}, "timeZone": {"America/New_York"}}
	for _, tc := range []struct {
		name, mode, start, end       string
		tasks, approval, publication map[string][]string
	}{
		{"due period", "", "2025-03-09", "2025-03-09",
			map[string][]string{"todo": {taskStart, taskLast}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared, reopened}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared}}},
		{"completed period", "completed", "2025-03-09", "2025-03-09",
			map[string][]string{"done": {taskBefore}},
			map[string][]string{"on_time": {equality}, "late": {late}},
			map[string][]string{"on_time": {equality}, "late": {late}}},
		{"start only", "due", "2025-03-09", "",
			map[string][]string{"todo": {taskStart, taskLast}, "in_progress": {taskEnd}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared, reopened}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared}, "pending": {reopened}}},
		{"end only", "due", "", "2025-03-09",
			map[string][]string{"todo": {taskStart, taskLast}, "done": {taskBefore}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared, reopened}, "late": {late}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared}, "late": {late}}},
		{"unbounded completed mode", "completed", "", "",
			map[string][]string{"todo": {taskStart, taskLast}, "done": {taskBefore}, "in_progress": {taskEnd}, "backlog": {taskUndated}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared, reopened}, "late": {late}},
			map[string][]string{"on_time": {equality}, "overdue": {unshared}, "late": {late}, "pending": {reopened}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{"clientId": {clientID}, "mode": {tc.mode}, "start": {tc.start}, "end": {tc.end}, "timeZone": {"America/New_York"}}
			var counts summary
			serverStart := time.Now().Truncate(time.Millisecond)
			request(t, "", "manager", query, http.StatusOK, &counts)
			if counts.AsOf.Before(serverStart) || counts.AsOf.After(time.Now()) {
				t.Fatalf("asOf is outside the request interval: %s", counts.AsOf)
			}
			query.Set("asOf", counts.AsOf.Format(time.RFC3339Nano))
			query.Set("limit", "1")
			for _, metric := range []struct {
				name     string
				statuses []string
				counts   map[string]int
				items    map[string][]string
			}{
				{"tasks", []string{"backlog", "todo", "in_progress", "done"}, counts.Tasks, tc.tasks},
				{"approval", []string{"pending", "overdue", "on_time", "late"}, counts.Approval, tc.approval},
				{"publication", []string{"pending", "overdue", "on_time", "late"}, counts.Publication, tc.publication},
			} {
				wantCounts := make(map[string]int)
				for _, status := range metric.statuses {
					wantCounts[status] = len(metric.items[status])
				}
				if !maps.Equal(metric.counts, wantCounts) {
					t.Fatalf("%s counts = %v, want %v", metric.name, metric.counts, wantCounts)
				}
				query.Set("metric", metric.name)
				for _, status := range metric.statuses {
					query.Set("status", status)
					query.Del("cursor")
					want := slices.Clone(metric.items[status])
					slices.Sort(want)
					slices.Reverse(want)
					var got []string
					for {
						var records page[dashboardRecord]
						request(t, "/records", "manager", query, http.StatusOK, &records)
						if records.Items == nil || len(records.Items) > 1 {
							t.Fatalf("invalid page: %#v", records)
						}
						for _, item := range records.Items {
							if item.ClientID != clientID || item.Status != status || item.Title == "" {
								t.Fatalf("invalid record: %#v", item)
							}
							if item.ID == equality {
								deadline := start
								if metric.name == "publication" {
									deadline = last
								}
								if item.DueAt == nil || !item.DueAt.Equal(deadline) || item.CompletedAt == nil || !item.CompletedAt.Equal(deadline) {
									t.Fatalf("incorrect equality record timestamps: %#v", item)
								}
							}
							if item.ID == unshared && item.CompletedAt != nil {
								t.Fatalf("unqualified completion returned: %v", item.CompletedAt)
							}
							got = append(got, item.ID)
						}
						if records.NextCursor == "" {
							break
						}
						if len(records.Items) != 1 || records.NextCursor != records.Items[0].ID || len(got) >= len(want) {
							t.Fatalf("unexpected cursor %q after %v", records.NextCursor, got)
						}
						query.Set("cursor", records.NextCursor)
					}
					if !slices.Equal(got, want) {
						t.Fatalf("%s/%s IDs = %v, want %v", metric.name, status, got, want)
					}
				}
			}
		})
	}

	t.Run("midnight rollback", func(t *testing.T) {
		const rollbackClient = "rollback-client"
		taskIDs, pieceIDs := []string{}, []string{}
		for _, value := range []string{
			"2009-11-01T02:30:00Z", "2009-11-01T03:00:00Z", "2009-11-01T03:30:00Z", "2009-11-01T04:00:00Z",
		} {
			at, err := time.Parse(time.RFC3339, value)
			if err != nil {
				t.Fatal(err)
			}
			taskIDs = append(taskIDs, addTask(agency, rollbackClient, "done", &at, &at))
			pieceIDs = append(pieceIDs, addPiece(agency, rollbackClient, "draft", "shared", at, at, &at, &at))
		}
		addTask(agency, rollbackClient, "done", nil, nil)
		for _, mode := range []string{"due", "completed"} {
			for _, tc := range []struct {
				name, zone, start, end string
				positions              []int
			}{
				{"Oct 31", "America/Goose_Bay", "2009-10-31", "2009-10-31", []int{0, 2}},
				{"Nov 1", "America/Goose_Bay", "2009-11-01", "2009-11-01", []int{1, 3}},
				{"upper bound", "America/Goose_Bay", "", "2009-10-31", []int{0, 2}},
				{"lower bound", "America/Goose_Bay", "2009-11-01", "", []int{1, 3}},
				{"both days", "America/Goose_Bay", "2009-10-31", "2009-11-01", []int{0, 1, 2, 3}},
				{"default zone", "", "2009-11-01", "2009-11-01", []int{0, 1, 2, 3}},
				{"skipped day", "Pacific/Apia", "2011-12-30", "2011-12-30", nil},
			} {
				t.Run(mode+"/"+tc.name, func(t *testing.T) {
					query := url.Values{"clientId": {rollbackClient}, "mode": {mode}, "timeZone": {tc.zone},
						"start": {tc.start}, "end": {tc.end}}
					var counts summary
					request(t, "", "manager", query, http.StatusOK, &counts)
					query.Set("asOf", counts.AsOf.Format(time.RFC3339Nano))
					for _, metric := range []struct {
						name, status string
						count        int
						ids          []string
					}{
						{"tasks", "done", counts.Tasks["done"], taskIDs},
						{"approval", "on_time", counts.Approval["on_time"], pieceIDs},
						{"publication", "on_time", counts.Publication["on_time"], pieceIDs},
					} {
						if metric.count != len(tc.positions) {
							t.Errorf("%s count = %d, want %d", metric.name, metric.count, len(tc.positions))
						}
						query.Set("metric", metric.name)
						query.Set("status", metric.status)
						var records page[dashboardRecord]
						request(t, "/records", "manager", query, http.StatusOK, &records)
						var got, want []string
						for _, record := range records.Items {
							got = append(got, record.ID)
						}
						for _, i := range tc.positions {
							want = append(want, metric.ids[i])
						}
						slices.Sort(got)
						slices.Sort(want)
						if !slices.Equal(got, want) || records.NextCursor != "" {
							t.Errorf("%s IDs = %v with cursor %q, want %v", metric.name, got, records.NextCursor, want)
						}
					}
				})
			}
		}
	})

	t.Run("asOf drives overdue classification", func(t *testing.T) {
		var counts summary
		request(t, "", "manager", period, http.StatusOK, &counts)
		// The deadline is past at request time. At the supplied asOf it was
		// exactly due, so it belongs to the pending drill-down.
		query := url.Values{"metric": {"approval"}, "status": {"pending"}, "clientId": {clientID}, "asOf": {last.Format(time.RFC3339Nano)}}
		var records page[dashboardRecord]
		request(t, "/records", "manager", query, http.StatusOK, &records)
		if counts.Approval["overdue"] != 2 || len(records.Items) != 2 ||
			!slices.ContainsFunc(records.Items, func(item dashboardRecord) bool { return item.ID == reopened }) {
			t.Fatalf("server-time counts = %v, supplied-time records = %#v", counts.Approval, records.Items)
		}
	})

	t.Run("authorization and validation", func(t *testing.T) {
		request(t, "", "contributor", nil, http.StatusForbidden, nil)
		request(t, "/records", "contributor", nil, http.StatusForbidden, nil)
		for _, raw := range []string{
			"mode=shipped", "start=2025-02-29", "start=2025-03-10&end=2025-03-09", "timeZone=Mars/Olympus", "timeZone=Local",
		} {
			query, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			request(t, "", "manager", query, http.StatusBadRequest, nil)
		}
		for _, raw := range []string{
			"metric=tasks&status=late", "metric=other&status=pending", "metric=approval&status=pending&cursor=bad", "metric=tasks&status=todo&limit=0",
		} {
			query, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			query.Set("asOf", start.Format(time.RFC3339))
			request(t, "/records", "manager", query, http.StatusBadRequest, nil)
		}
		request(t, "/records", "manager", url.Values{"metric": {"tasks"}, "status": {"todo"}}, http.StatusBadRequest, nil)
	})
}
