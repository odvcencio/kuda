package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CSRFInputName is the standard hidden form field name emitted by Form().
const CSRFInputName = "_kd_csrf"

// CSRFHeaderName is the standard header for JSON/fetch Server Action calls.
const CSRFHeaderName = "X-KD-CSRF"

// CSRFManager mints and verifies stateless HMAC-SHA256 CSRF tokens bound to session IDs.
type CSRFManager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewCSRFManager constructs a CSRF manager. If secret is empty, 32 random bytes are generated.
func NewCSRFManager(secret []byte, ttl time.Duration) *CSRFManager {
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	return &CSRFManager{
		secret: append([]byte(nil), secret...),
		ttl:    ttl,
		now:    time.Now,
	}
}

// Issue mints a session-bound HMAC-SHA256 CSRF token.
func (m *CSRFManager) Issue(sessionID string) string {
	exp := m.now().Add(m.ttl).Unix()
	var nonce [12]byte
	_, _ = rand.Read(nonce[:])
	payload := fmt.Sprintf("%d.%s", exp, hex.EncodeToString(nonce[:]))
	mac := m.sign(sessionID, payload)
	return payload + "." + mac
}

// Verify checks token format, expiration, and constant-time HMAC equality.
func (m *CSRFManager) Verify(sessionID, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || m.now().Unix() > exp {
		return false
	}
	payload := parts[0] + "." + parts[1]
	want := m.sign(sessionID, payload)
	return subtle.ConstantTimeCompare([]byte(want), []byte(parts[2])) == 1
}

func (m *CSRFManager) sign(sessionID, payload string) string {
	h := hmac.New(sha256.New, m.secret)
	_, _ = h.Write([]byte(sessionID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

// ActionContext provides typed access to progressive form or JSON inputs.
type ActionContext struct {
	Req     *Request
	Form    url.Values
	JSONRaw json.RawMessage
	IsJSON  bool
}

// Value returns a form field value or empty string.
func (c *ActionContext) Value(key string) string {
	return c.Form.Get(key)
}

// DecodeJSON unmarshals a JSON action payload into dst.
func (c *ActionContext) DecodeJSON(dst any) error {
	if len(c.JSONRaw) == 0 {
		return fmt.Errorf("web: empty JSON action payload")
	}
	return json.Unmarshal(c.JSONRaw, dst)
}

// ActionResult configures progressive redirect, fragment, or JSON responses.
type ActionResult struct {
	Status   int    `json:"status,omitempty"`
	Redirect string `json:"redirect,omitempty"`
	Data     any    `json:"data,omitempty"`
	HTML     *Node  `json:"-"`
}

// Action defines a CSRF-protected progressive Server Action.
type Action struct {
	Name         string
	Path         string // Defaults to "/_kuda/action/" + Name.
	CSRFDisabled bool   // Defaults to false (CSRF required).
	Handler      func(ctx *ActionContext) (ActionResult, error)
}

// MountAction registers a progressive Server Action on r with automatic CSRF
// verification and dual HTML-form / JSON-fetch content negotiation.
func (r *Router) MountAction(act Action) error {
	if act.Name == "" || act.Handler == nil {
		return fmt.Errorf("web: MountAction requires non-empty Name and Handler")
	}
	path := act.Path
	if path == "" {
		path = "/_kuda/action/" + act.Name
	}
	if !act.CSRFDisabled && r.CSRF == nil {
		r.CSRF = NewCSRFManager(nil, 0)
	}
	r.POST(path, func(req *Request, resp *Response) error {
		ct := strings.ToLower(req.Headers.Get("Content-Type"))
		ctx := &ActionContext{
			Req:  req,
			Form: make(url.Values),
		}
		var csrfTok string
		if strings.Contains(ct, "application/json") {
			ctx.IsJSON = true
			ctx.JSONRaw = append(json.RawMessage(nil), req.Body...)
			csrfTok = req.Headers.Get(CSRFHeaderName)
		} else {
			vals, err := url.ParseQuery(string(req.Body))
			if err != nil {
				return resp.WriteJSON(http.StatusBadRequest, map[string]string{"error": "invalid form body"})
			}
			ctx.Form = vals
			csrfTok = vals.Get(CSRFInputName)
			if csrfTok == "" {
				csrfTok = req.Headers.Get(CSRFHeaderName)
			}
		}

		if !act.CSRFDisabled && !r.CSRF.Verify(req.Session, csrfTok) {
			return resp.WriteJSON(http.StatusForbidden, map[string]string{"error": "invalid or missing CSRF token"})
		}

		res, err := act.Handler(ctx)
		if err != nil {
			return resp.WriteJSON(http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		}
		status := res.Status
		if status == 0 {
			status = http.StatusOK
		}
		if ctx.IsJSON {
			return resp.WriteJSON(status, res)
		}
		if res.Redirect != "" {
			safe, ok := SafeURL(res.Redirect)
			if !ok {
				return resp.WriteJSON(http.StatusBadRequest, map[string]string{"error": "unsafe redirect URL"})
			}
			resp.Headers.Set("Location", safe)
			resp.Status = http.StatusSeeOther
			return nil
		}
		if res.HTML != nil {
			return resp.WriteHTML(status, *res.HTML)
		}
		return resp.WriteJSON(status, res)
	})
	return nil
}
