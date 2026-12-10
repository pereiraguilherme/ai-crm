package workspace

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
	_ "time/tzdata"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type dashboardMetric struct {
	collection string
	due        string
	completed  string
	statuses   []string
}

var milestoneStatuses = []string{"pending", "overdue", "on_time", "late"}

var dashboardMetrics = map[string]dashboardMetric{
	"tasks":       {"tasks", "dueAt", "completedAt", []string{"backlog", "todo", "in_progress", "done"}},
	"approval":    {"content", "approvalDueAt", "approvedAt", milestoneStatuses},
	"publication": {"content", "publishingDueAt", "publishedAt", milestoneStatuses},
}

type dashboardFilters struct {
	clientID string
	mode     string
	dates    bson.M
	asOf     time.Time
}

type dashboardRecord struct {
	ID          string     `bson:"_id" json:"id"`
	Title       string     `bson:"title" json:"title"`
	ClientID    string     `bson:"clientId" json:"clientId"`
	Status      string     `bson:"status" json:"status"`
	DueAt       *time.Time `bson:"dueAt" json:"dueAt"`
	CompletedAt *time.Time `bson:"completedAt" json:"completedAt"`
}

func parseDashboardFilters(query url.Values, asOf time.Time) (dashboardFilters, error) {
	filters := dashboardFilters{clientID: query.Get("clientId"), mode: query.Get("mode"), asOf: asOf}
	switch filters.mode {
	case "":
		filters.mode = "due"
	case "due", "completed":
	default:
		return filters, badInput
	}

	location := time.UTC
	if zone := query.Get("timeZone"); zone != "" {
		var err error
		location, err = time.LoadLocation(zone)
		if err != nil || zone == "Local" {
			return filters, badInput
		}
	}
	filters.dates = bson.M{}
	var startDay time.Time
	if start := query.Get("start"); start != "" {
		var err error
		startDay, err = time.Parse(time.DateOnly, start)
		if err != nil {
			return filters, badInput
		}
		filters.dates["$gte"] = dashboardDayBoundary(startDay, location)
	}
	if end := query.Get("end"); end != "" {
		endDay, err := time.Parse(time.DateOnly, end)
		if err != nil || (query.Get("start") != "" && endDay.Before(startDay)) {
			return filters, badInput
		}
		filters.dates["$lt"] = dashboardDayBoundary(endDay.AddDate(0, 0, 1), location)
	}
	return filters, nil
}

// day encodes the civil date at UTC midnight. Walk the zone intervals in
// order to choose the first midnight when repeated, or the first valid
// instant after midnight when a clock change skips it.
func dashboardDayBoundary(day time.Time, location *time.Location) time.Time {
	for instant := day.Add(-24 * time.Hour); ; {
		local := instant.In(location)
		_, offset := local.Zone()
		_, until := local.ZoneBounds()
		candidate := day.Add(-time.Duration(offset) * time.Second)
		if candidate.Before(instant) {
			candidate = instant
		}
		if until.IsZero() {
			return candidate
		}
		until = until.UTC()
		if !until.After(instant) {
			// Extrapolated Go zone bounds can end a leap year a day early.
			until = time.Date(instant.Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)
		}
		if candidate.Before(until) {
			return candidate
		}
		instant = until
	}
}

func (m dashboardMetric) pipeline(a actor, filters dashboardFilters, after string) mongo.Pipeline {
	match := bson.M{"agencyId": a.AgencyID}
	if filters.clientID != "" {
		match["clientId"] = filters.clientID
	}
	if after != "" {
		match["_id"] = bson.M{"$lt": after}
	}
	if len(filters.dates) != 0 {
		field := m.due
		if filters.mode == "completed" {
			field = m.completed
		}
		match[field] = filters.dates
	}
	due := "$" + m.due
	var completed any = bson.M{"$ifNull": bson.A{"$" + m.completed, nil}}
	if m.completed == "approvedAt" {
		// Review activation sets approvalVersionId to the shared version.
		// Customer decisions for that version alone can set approvedAt.
		shared := bson.M{"$ne": bson.A{bson.M{"$ifNull": bson.A{"$approvalVersionId", ""}}, ""}}
		completed = bson.M{"$cond": bson.A{shared, completed, nil}}
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$project", Value: bson.M{
			"title": 1, "clientId": 1, "status": 1, "dueAt": bson.M{"$ifNull": bson.A{due, nil}}, "completedAt": completed,
		}}},
	}
	if m.completed == "approvedAt" && filters.mode == "completed" && len(filters.dates) != 0 {
		// The raw timestamp range can use an index. Require qualified
		// evidence as well after computing the completion timestamp.
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: bson.M{"completedAt": bson.M{"$ne": nil}}}})
	}
	if m.collection == "content" {
		timeliness := bson.M{"$cond": bson.A{bson.M{"$lte": bson.A{"$completedAt", "$dueAt"}}, "on_time", "late"}}
		open := bson.M{"$cond": bson.A{bson.M{"$lt": bson.A{"$dueAt", filters.asOf}}, "overdue", "pending"}}
		status := bson.M{"$cond": bson.A{bson.M{"$ne": bson.A{"$completedAt", nil}}, timeliness, open}}
		pipeline = append(pipeline, bson.D{{Key: "$set", Value: bson.M{"status": status}}})
	}
	return pipeline
}

func (s service) dashboard(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	asOf := time.Now().UTC().Truncate(time.Millisecond)
	filters, err := parseDashboardFilters(r.URL.Query(), asOf)
	if err != nil {
		return nil, err
	}

	result := bson.M{"asOf": asOf}
	for name, metric := range dashboardMetrics {
		counts := make(map[string]int, len(metric.statuses))
		for _, status := range metric.statuses {
			counts[status] = 0
		}
		pipeline := append(metric.pipeline(a, filters, ""), bson.D{{Key: "$group", Value: bson.M{
			"_id": "$status", "count": bson.M{"$sum": 1},
		}}})
		rows, err := s.collection(metric.collection).Aggregate(ctx, pipeline)
		if err != nil {
			return nil, err
		}
		var groups []struct {
			Status string `bson:"_id"`
			Count  int    `bson:"count"`
		}
		if err := rows.All(ctx, &groups); err != nil {
			return nil, err
		}
		for _, group := range groups {
			if _, ok := counts[group.Status]; ok {
				counts[group.Status] = group.Count
			}
		}
		result[name] = counts
	}
	return result, nil
}

func (s service) dashboardRecords(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	query := r.URL.Query()
	metric, ok := dashboardMetrics[query.Get("metric")]
	status := query.Get("status")
	if !ok || !slices.Contains(metric.statuses, status) {
		return nil, badInput
	}
	asOf, err := time.Parse(time.RFC3339Nano, query.Get("asOf"))
	if err != nil {
		return nil, badInput
	}
	filters, err := parseDashboardFilters(query, asOf)
	if err != nil {
		return nil, err
	}
	limit := 50
	if input := query.Get("limit"); input != "" {
		limit, err = strconv.Atoi(input)
		if err != nil || limit < 1 || limit > 100 {
			return nil, badInput
		}
	}
	after := query.Get("cursor")
	if after != "" {
		if _, err := bson.ObjectIDFromHex(after); err != nil {
			return nil, badInput
		}
	}
	pipeline := append(metric.pipeline(a, filters, after),
		bson.D{{Key: "$match", Value: bson.M{"status": status}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: -1}}}},
		bson.D{{Key: "$limit", Value: limit + 1}},
	)
	rows, err := s.collection(metric.collection).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	result := page[dashboardRecord]{Items: []dashboardRecord{}}
	if err := rows.All(ctx, &result.Items); err != nil {
		return nil, err
	}
	if len(result.Items) > limit {
		result.Items = result.Items[:limit]
		result.NextCursor = result.Items[limit-1].ID
	}
	return result, nil
}
