package billing

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"lykeion/server/internal/plan"
)

const (
	appleBundle     = "tech.lykeion.mobile"
	appleProduction = "https://api.storekit.apple.com"
	appleSandbox    = "https://api.storekit-sandbox.apple.com"
)

var (
	ErrAppleUnknown     = errors.New("Apple does not know this purchase")                //nolint:staticcheck // shown to people
	ErrAppleUnavailable = errors.New("Apple did not answer; try again in a few minutes") //nolint:staticcheck // shown to people
)

// appleProducts is what the app sells, by App Store product id.
var appleProducts = map[string]Price{
	appleBundle + ".lab.monthly":   {Plan: plan.Lab, Period: "month"},
	appleBundle + ".lab.yearly":    {Plan: plan.Lab, Period: "year"},
	appleBundle + ".group.monthly": {Plan: plan.Group, Period: "month"},
	appleBundle + ".group.yearly":  {Plan: plan.Group, Period: "year"},
}

var appleTransaction = regexp.MustCompile(`^[0-9]{1,32}$`)

// Apple asks the App Store Server API about one subscription. Production and
// Sandbox are base URLs; empty means Apple's own.
type Apple struct {
	Key                 *ecdsa.PrivateKey
	KeyID, IssuerID     string
	Production, Sandbox string
}

// ParseAppleKey reads the base64 of Apple's .p8 file.
func ParseAppleKey(encoded string) (*ecdsa.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, errors.New("the Apple key is not base64")
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("the Apple key is not a PEM file")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("the Apple key is not PKCS#8")
	}
	ec, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("the Apple key is not an EC key")
	}
	return ec, nil
}

type appleSubscription struct {
	Original  string
	Workspace uuid.UUID // uuid.Nil without an account token
	Price     Price     // zero when the product is not ours
	Status    string    // our word for it
	Expires   *time.Time
	AutoRenew bool
	Sandbox   bool
}

// appleStatus maps Apple's subscription status to Stripe's words, which
// plan.Live understands.
var appleStatus = map[int]string{1: "active", 2: "canceled", 3: "unpaid", 4: "past_due", 5: "canceled"}

type appleAnswer struct {
	BundleID string `json:"bundleId"`
	Data     []struct {
		LastTransactions []struct {
			Status                int    `json:"status"`
			OriginalTransactionID string `json:"originalTransactionId"`
			SignedTransactionInfo string `json:"signedTransactionInfo"`
			SignedRenewalInfo     string `json:"signedRenewalInfo"`
		} `json:"lastTransactions"`
	} `json:"data"`
}

type appleTransactionInfo struct {
	OriginalTransactionID string `json:"originalTransactionId"`
	BundleID              string `json:"bundleId"`
	ProductID             string `json:"productId"`
	ExpiresDate           int64  `json:"expiresDate"`
	AppAccountToken       string `json:"appAccountToken"`
	Environment           string `json:"environment"`
}

// subscription asks Apple's production API, then its sandbox when production
// doesn't know the transaction (App Review and TestFlight buy in the sandbox).
func (a *Apple) subscription(ctx context.Context, transaction string) (appleSubscription, error) {
	if !appleTransaction.MatchString(transaction) {
		return appleSubscription{}, ErrAppleUnknown
	}
	for _, base := range []struct{ url, fallback string }{{a.Production, appleProduction}, {a.Sandbox, appleSandbox}} {
		if base.url == "" {
			base.url = base.fallback
		}
		body, err := a.get(ctx, base.url+"/inApps/v1/subscriptions/"+transaction)
		if errors.Is(err, ErrAppleUnknown) {
			continue
		}
		if err != nil {
			return appleSubscription{}, err
		}
		return a.pick(body)
	}
	return appleSubscription{}, ErrAppleUnknown
}

func (a *Apple) get(ctx context.Context, url string) ([]byte, error) {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": a.IssuerID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"aud": "appstoreconnect-v1", "bid": appleBundle,
	})
	token.Header["kid"] = a.KeyID
	signed, err := token.SignedString(a.Key)
	if err != nil {
		slog.Error("Apple token not signed")
		return nil, ErrAppleUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, ErrAppleUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+signed)
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		// err can hold the URL but never the headers.
		slog.Error("Apple did not answer", "err", err)
		return nil, ErrAppleUnavailable
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusNotFound, res.StatusCode == http.StatusBadRequest:
		return nil, ErrAppleUnknown
	case res.StatusCode != http.StatusOK || err != nil:
		slog.Error("Apple refused", "status", res.StatusCode)
		return nil, ErrAppleUnavailable
	}
	return body, nil
}

// pick chooses one subscription from the answer: a live one first, then the
// latest expiry.
func (a *Apple) pick(body []byte) (appleSubscription, error) {
	var answer appleAnswer
	if json.Unmarshal(body, &answer) != nil {
		slog.Error("Apple sent an unreadable answer")
		return appleSubscription{}, ErrAppleUnavailable
	}
	if answer.BundleID != appleBundle {
		return appleSubscription{}, ErrAppleUnknown
	}
	var best appleSubscription
	var found bool
	for _, d := range answer.Data {
		for _, t := range d.LastTransactions {
			status, ok := appleStatus[t.Status]
			var info appleTransactionInfo
			if !ok || appleDecode(t.SignedTransactionInfo, &info) != nil {
				slog.Error("Apple sent a subscription we can't read", "status", t.Status)
				return appleSubscription{}, ErrAppleUnavailable
			}
			if info.BundleID != appleBundle {
				continue
			}
			s := appleSubscription{Original: info.OriginalTransactionID, Price: appleProducts[info.ProductID], Status: status, Sandbox: info.Environment == "Sandbox"}
			if t.OriginalTransactionID != "" {
				s.Original = t.OriginalTransactionID
			}
			if info.ExpiresDate > 0 {
				e := time.UnixMilli(info.ExpiresDate).UTC()
				s.Expires = &e
			}
			if token, err := uuid.Parse(info.AppAccountToken); err == nil {
				s.Workspace = token
			}
			var renewal struct {
				AutoRenewStatus int `json:"autoRenewStatus"`
			}
			if t.SignedRenewalInfo != "" && appleDecode(t.SignedRenewalInfo, &renewal) == nil {
				s.AutoRenew = renewal.AutoRenewStatus == 1
			}
			if !found || appleBetter(s, best) {
				best, found = s, true
			}
		}
	}
	if !found {
		return appleSubscription{}, ErrAppleUnknown
	}
	return best, nil
}

func appleLive(s appleSubscription) bool { return s.Status == "active" || s.Status == "past_due" }

func appleBetter(a, b appleSubscription) bool {
	if appleLive(a) != appleLive(b) {
		return appleLive(a)
	}
	return a.Expires != nil && (b.Expires == nil || a.Expires.After(*b.Expires))
}

// appleDecode reads a signed part (header.payload.signature) without checking
// its signature or certificate chain. Only what Apple's API sent over TLS, in
// answer to our own request, may decide a plan. From a webhook body, take
// nothing beyond the transaction id, which is then read again from Apple.
func appleDecode(signed string, into any) error {
	parts := strings.Split(signed, ".")
	if len(parts) != 3 {
		return errors.New("not a signed part")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("signed part: %w", err)
	}
	return json.Unmarshal(raw, into)
}
