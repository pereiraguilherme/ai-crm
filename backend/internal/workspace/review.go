package workspace

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

var reviewExpired = &problem{status: http.StatusGone, code: "review_expired"}
var reviewUnavailable = &problem{status: http.StatusServiceUnavailable, code: "review_unavailable"}

type review struct {
	ID            string        `bson:"_id" json:"id"`
	AgencyID      string        `bson:"agencyId" json:"-"`
	ClientID      string        `bson:"clientId" json:"clientId"`
	ManagerID     string        `bson:"managerId" json:"-"`
	PreparationID string        `bson:"preparationId" json:"preparationId"`
	ReplacedBy    string        `bson:"replacedBy,omitempty" json:"-"`
	Pieces        []reviewPiece `bson:"pieces" json:"pieces"`
	ExpiresAt     time.Time     `bson:"expiresAt" json:"expiresAt"`
	CreatedAt     time.Time     `bson:"createdAt" json:"createdAt"`
}

func (r review) identifier() string        { return r.ID }
func (r review) active(now time.Time) bool { return r.ReplacedBy == "" && now.Before(r.ExpiresAt) }

type reviewPiece struct {
	ContentID string          `bson:"contentId" json:"contentId"`
	VersionID string          `bson:"versionId" json:"versionId"`
	Assets    []preparedAsset `bson:"assets" json:"-"`
	Creative  Creative        `bson:"creative" json:"-"`
}

type reviewDecision struct {
	ID        string    `bson:"_id" json:"id"`
	ReviewID  string    `bson:"reviewId" json:"-"`
	AgencyID  string    `bson:"agencyId" json:"-"`
	ContentID string    `bson:"contentId" json:"contentId"`
	VersionID string    `bson:"versionId" json:"versionId"`
	Outcome   string    `bson:"outcome" json:"outcome"`
	Feedback  string    `bson:"feedback" json:"feedback,omitempty"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
}

type reviewAccess struct {
	origin      string
	key         []byte
	storage     *media.Storage
	reviewLimit int
	totalLimit  int
	mu          sync.Mutex
	total       int
	perReview   map[string]int
}

func NewReviewAccess() (*reviewAccess, error) {
	configured := os.Getenv("REVIEW_SIGNING_KEY")
	if configured == "" {
		return nil, nil
	}
	key, err := hex.DecodeString(configured)
	if err != nil || len(key) < 32 {
		return nil, errors.New("REVIEW_SIGNING_KEY must contain at least 32 random bytes encoded as hex")
	}
	origin, err := canonicalReviewOrigin(os.Getenv("APP_ORIGIN"))
	if err != nil {
		return nil, err
	}
	storage, err := media.NewStorage(os.Getenv("PREVIEW_STORAGE_ENDPOINT"), os.Getenv("PREVIEW_STORAGE_BUCKET"),
		os.Getenv("PREVIEW_STORAGE_ACCESS_KEY"), os.Getenv("PREVIEW_STORAGE_SECRET_KEY"))
	if err != nil {
		return nil, err
	}
	reviewLimit, err := reviewStreamLimit("REVIEW_STREAMS_PER_LINK", 4)
	if err != nil {
		return nil, err
	}
	totalLimit, err := reviewStreamLimit("REVIEW_STREAMS_PER_INSTANCE", 8)
	if err != nil {
		return nil, err
	}
	return &reviewAccess{origin: origin, key: key, storage: storage,
		reviewLimit: reviewLimit, totalLimit: totalLimit, perReview: map[string]int{}}, nil
}

func canonicalReviewOrigin(value string) (string, error) {
	invalidOrigin := errors.New("APP_ORIGIN must be an HTTPS origin or an HTTP localhost origin")
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(value, "#") {
		return "", invalidOrigin
	}
	host := u.Hostname()
	for _, char := range host {
		if char > 127 {
			return "", errors.New("APP_ORIGIN must use the browser's ASCII hostname, including Punycode for internationalized domains")
		}
	}
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" || ip.Is4In6() {
			return "", errors.New("APP_ORIGIN must use a valid IPv6 host without a zone or mapped IPv4 address")
		}
		host = ip.String()
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1")) {
		return "", invalidOrigin
	}
	if port := u.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return "", invalidOrigin
		}
		if (u.Scheme == "https" && number != 443) || (u.Scheme == "http" && number != 80) {
			return u.Scheme + "://" + net.JoinHostPort(host, strconv.FormatUint(number, 10)), nil
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, nil
}

func reviewStreamLimit(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return limit, nil
}

func (a *reviewAccess) secret(id string) string {
	digest := hmac.New(sha256.New, a.key)
	_, _ = io.WriteString(digest, "customer-review:"+id)
	return base64.RawURLEncoding.EncodeToString(digest.Sum(nil))
}

func (a *reviewAccess) url(id string) string { return a.origin + "/review/" + id + "#" + a.secret(id) }
func customerPath(id string) string          { return "/api/review/" + id }

func customerTokenDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func activeReviewFilter(id string, now time.Time) bson.M {
	return bson.M{"_id": id, "expiresAt": bson.M{"$gt": now}, "$or": bson.A{
		bson.M{"replacedBy": ""}, bson.M{"replacedBy": bson.M{"$exists": false}},
	}}
}

func RegisterCustomerReviews(router *http.ServeMux, store *identity.Store, access *reviewAccess) {
	s := service{store: store, reviewAccess: access}
	router.HandleFunc("POST /api/review/{reviewId}/session", s.exchangeReview)
	router.HandleFunc("GET /api/review/{reviewId}", s.customerRoute(false, s.customerReview))
	router.HandleFunc("GET /api/review/{reviewId}/media/{contentId}/{index}", s.customerRoute(false, s.customerMedia))
	router.HandleFunc("POST /api/review/{reviewId}/decisions/{contentId}", s.customerRoute(true, s.customerDecision))
}

func reviewHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (s service) liveReview(ctx context.Context, reviewID string) (review, error) {
	var link review
	err := s.collection("reviews").FindOne(ctx, activeReviewFilter(reviewID, time.Now().UTC())).Decode(&link)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return link, reviewExpired
	}
	return link, err
}

func (s service) exchangeReview(w http.ResponseWriter, r *http.Request) {
	reviewHeaders(w)
	if s.reviewAccess == nil {
		respondError(w, reviewUnavailable)
		return
	}
	if r.Header.Get("Origin") != s.reviewAccess.origin {
		respondError(w, forbidden)
		return
	}
	var data struct {
		Secret string `json:"secret"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil || decoder.Decode(new(any)) != io.EOF {
		respondError(w, badInput)
		return
	}
	id := r.PathValue("reviewId")
	if subtle.ConstantTimeCompare([]byte(data.Secret), []byte(s.reviewAccess.secret(id))) != 1 {
		respondError(w, reviewExpired)
		return
	}
	link, err := s.liveReview(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		respondError(w, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	_, err = s.collection("review_sessions").InsertOne(r.Context(), bson.M{"_id": customerTokenDigest(token), "reviewId": id, "expiresAt": link.ExpiresAt})
	if err != nil {
		respondError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "review_session", Value: token, Path: customerPath(id),
		Expires: link.ExpiresAt, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s service) customerRoute(write bool, handle func(http.ResponseWriter, *http.Request, review)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reviewHeaders(w)
		if s.reviewAccess == nil {
			respondError(w, reviewUnavailable)
			return
		}
		if write && r.Header.Get("Origin") != s.reviewAccess.origin {
			respondError(w, forbidden)
			return
		}
		cookie, err := r.Cookie("review_session")
		if err != nil {
			respondError(w, reviewExpired)
			return
		}
		reviewID := r.PathValue("reviewId")
		session := bson.M{"_id": customerTokenDigest(cookie.Value), "reviewId": reviewID,
			"expiresAt": bson.M{"$gt": time.Now().UTC()}}
		if err = s.collection("review_sessions").FindOne(r.Context(), session).Err(); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				err = reviewExpired
			}
			respondError(w, err)
			return
		}
		link, err := s.liveReview(r.Context(), reviewID)
		if err != nil {
			respondError(w, err)
			return
		}
		handle(w, r, link)
	}
}

func (s service) customerReview(w http.ResponseWriter, r *http.Request, link review) {
	rows, err := s.collection("review_decisions").Find(r.Context(), bson.M{"agencyId": link.AgencyID, "reviewId": link.ID})
	if err != nil {
		respondError(w, err)
		return
	}
	defer rows.Close(r.Context())
	decisions := map[string]reviewDecision{}
	for rows.Next(r.Context()) {
		var decision reviewDecision
		if err := rows.Decode(&decision); err != nil {
			respondError(w, err)
			return
		}
		decisions[decision.ContentID] = decision
	}
	if err := rows.Err(); err != nil {
		respondError(w, err)
		return
	}

	pieces := make([]bson.M, 0, len(link.Pieces))
	for _, piece := range link.Pieces {
		assets := make([]bson.M, 0, len(piece.Assets))
		for i, asset := range piece.Assets {
			assets = append(assets, bson.M{"mime": asset.MIME, "size": asset.Size,
				"url": fmt.Sprintf("%s/media/%s/%d", customerPath(link.ID), piece.ContentID, i)})
		}
		entry := bson.M{"contentId": piece.ContentID, "versionId": piece.VersionID, "title": piece.Creative.Title,
			"caption": piece.Creative.Caption, "layout": piece.Creative.Layout, "aspectRatio": piece.Creative.AspectRatio, "assets": assets}
		if decision, ok := decisions[piece.ContentID]; ok {
			entry["decision"] = decision
		}
		pieces = append(pieces, entry)
	}
	respond(w, http.StatusOK, bson.M{"expiresAt": link.ExpiresAt, "serverTime": time.Now().UTC(), "pieces": pieces})
}

var singleByteRange = regexp.MustCompile(`^bytes=([0-9]{1,18}-[0-9]{0,18}|-[0-9]{1,18})$`)

func validReviewRange(header string, size int64) bool {
	if header == "" {
		return true
	}
	if size <= 0 || !singleByteRange.MatchString(header) {
		return false
	}
	start, end, _ := strings.Cut(strings.TrimPrefix(header, "bytes="), "-")
	if start == "" {
		suffix, _ := strconv.ParseInt(end, 10, 64)
		return suffix > 0
	}
	first, _ := strconv.ParseInt(start, 10, 64)
	if first >= size {
		return false
	}
	if end == "" {
		return true
	}
	last, _ := strconv.ParseInt(end, 10, 64)
	return last >= first
}

func (s service) customerMedia(w http.ResponseWriter, r *http.Request, link review) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 {
		respondError(w, notFound)
		return
	}
	var asset preparedAsset
	for _, piece := range link.Pieces {
		if piece.ContentID == r.PathValue("contentId") && index < len(piece.Assets) {
			asset = piece.Assets[index]
			break
		}
	}
	if asset.Key == "" {
		respondError(w, notFound)
		return
	}
	byteRange := r.Header.Get("Range")
	if !validReviewRange(byteRange, asset.Size) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", asset.Size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if !s.reviewAccess.claimStream(link.ID) {
		w.Header().Set("Retry-After", "2")
		respond(w, http.StatusTooManyRequests, bson.M{"code": "media_busy"})
		return
	}
	defer s.reviewAccess.releaseStream(link.ID)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	obj, err := s.reviewAccess.storage.Open(ctx, asset.Key, byteRange)
	if err != nil {
		respondError(w, reviewUnavailable)
		return
	}
	defer obj.Body.Close()
	w.Header().Set("Content-Type", asset.MIME)
	w.Header().Set("Accept-Ranges", "bytes")
	if obj.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(obj.ContentLength, 10))
	}
	if obj.ContentRange != "" {
		w.Header().Set("Content-Range", obj.ContentRange)
		w.WriteHeader(http.StatusPartialContent)
	}
	if r.Method != http.MethodHead {
		deadline, _ := ctx.Deadline()
		stream := reviewStreamWriter{w, http.NewResponseController(w), deadline}
		if _, err := io.Copy(stream, obj.Body); err == nil {
			stream.setWriteDeadline()
			if err := stream.connection.Flush(); err == nil {
				_ = stream.connection.SetWriteDeadline(time.Time{})
			}
		}
	}
}

type reviewStreamWriter struct {
	response   http.ResponseWriter
	connection *http.ResponseController
	deadline   time.Time
}

func (w reviewStreamWriter) setWriteDeadline() {
	// An idle client can block a socket write even after storage reads time out.
	deadline := time.Now().Add(30 * time.Second)
	if w.deadline.Before(deadline) {
		deadline = w.deadline
	}
	_ = w.connection.SetWriteDeadline(deadline)
}

func (w reviewStreamWriter) Write(data []byte) (int, error) {
	w.setWriteDeadline()
	return w.response.Write(data)
}

func (a *reviewAccess) claimStream(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.total >= a.totalLimit || a.perReview[id] >= a.reviewLimit {
		return false
	}
	a.total++
	a.perReview[id]++
	return true
}

func (a *reviewAccess) releaseStream(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.total--
	a.perReview[id]--
	if a.perReview[id] == 0 {
		delete(a.perReview, id)
	}
}
