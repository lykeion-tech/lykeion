package billing

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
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
	// errAppleRefused is a 401: still unavailable to callers.
	errAppleRefused = fmt.Errorf("%w", ErrAppleUnavailable)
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
// Sandbox are base URLs; empty means Apple's own. Sandbox purchases (TestFlight,
// App Review) count only with AllowSandbox. Roots checks notifications; nil
// means Apple Root CA - G3.
type Apple struct {
	Key                 *ecdsa.PrivateKey
	KeyID, IssuerID     string
	Production, Sandbox string
	AllowSandbox        bool
	Roots               *x509.CertPool
}

// AppleRootCA-G3.cer is from https://www.apple.com/certificateauthority/,
// SHA-256 63:34:3A:BF:B8:9A:6A:03:EB:B5:7E:9B:3F:5F:A7:BE:7C:4F:5C:75:6F:30:17:B3:A8:C4:88:C3:65:3E:91:79.
//
//go:embed AppleRootCA-G3.cer
var appleRootDER []byte

var appleRoots = func() *x509.CertPool {
	root, err := x509.ParseCertificate(appleRootDER)
	if err != nil {
		panic(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	return pool
}()

// Apple marks the certificates that sign App Store data with these extensions.
var (
	appleLeafOID         = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	appleIntermediateOID = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

var appleHTTP = &http.Client{Timeout: 10 * time.Second}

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
// plan.Live understands. A lab keeps its plan while Apple retries a payment
// (3), as in the grace period (4).
var appleStatus = map[int]string{1: "active", 2: "canceled", 3: "past_due", 4: "past_due", 5: "canceled"}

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
	refused := false
	for i, base := range []struct{ url, fallback string }{{a.Production, appleProduction}, {a.Sandbox, appleSandbox}} {
		if i == 1 && !a.AllowSandbox {
			break
		}
		if base.url == "" {
			base.url = base.fallback
		}
		body, err := a.get(ctx, base.url+"/inApps/v1/subscriptions/"+transaction)
		switch {
		case errors.Is(err, ErrAppleUnknown):
			continue
		case (i == 0 && a.AllowSandbox && errors.Is(err, errAppleRefused)):
			// Until the app is first on the App Store, Apple's production API
			// refuses our key with 401, while its sandbox answers TestFlight
			// and App Review purchases.
			slog.Warn("Apple production refused our key; asking the sandbox")
			refused = true
			continue
		case errors.Is(err, errAppleRefused):
			slog.Error("Apple refused", "status", http.StatusUnauthorized)
			return appleSubscription{}, err
		case err != nil:
			return appleSubscription{}, err
		}
		return a.pick(body)
	}
	if refused {
		// Production never looked, so a sandbox miss says nothing about a
		// production purchase. Unknown is final to callers; stay transient.
		return appleSubscription{}, ErrAppleUnavailable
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
	res, err := appleHTTP.Do(req)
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
	case res.StatusCode == http.StatusUnauthorized:
		// subscription logs it: a Warn before launch, an Error otherwise.
		return nil, errAppleRefused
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

// verify checks that Apple signed a signed part (a JWS): its x5c chain leads
// to Apple's root through certificates Apple marks for App Store data, and its
// leaf signed it with ES256. Notifications are checked; answers to our own
// requests come over TLS from Apple and are not.
func (a *Apple) verify(signed string) error {
	roots := a.Roots
	if roots == nil {
		roots = appleRoots
	}
	_, err := jwt.Parse(signed, func(t *jwt.Token) (any, error) {
		x5c, _ := t.Header["x5c"].([]any)
		if len(x5c) < 2 {
			return nil, errors.New("no certificate chain")
		}
		var certs [2]*x509.Certificate
		for i := range certs {
			s, _ := x5c[i].(string)
			der, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return nil, err
			}
			if certs[i], err = x509.ParseCertificate(der); err != nil {
				return nil, err
			}
		}
		mid := x509.NewCertPool()
		mid.AddCert(certs[1])
		if _, err := certs[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: mid, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			return nil, err
		}
		if !appleMarked(certs[0], appleLeafOID) || !appleMarked(certs[1], appleIntermediateOID) {
			return nil, errors.New("not an App Store certificate")
		}
		key, ok := certs[0].PublicKey.(*ecdsa.PublicKey)
		if !ok {
			return nil, errors.New("not an EC key")
		}
		return key, nil
	}, jwt.WithValidMethods([]string{"ES256"}))
	return err
}

func appleMarked(c *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, e := range c.Extensions {
		if e.Id.Equal(oid) {
			return true
		}
	}
	return false
}

// appleDecode reads a signed part (header.payload.signature) without checking
// its signature: call verify first on anything not from our own request to
// Apple's API.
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
