package ses

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"pocketone.dev/ext/extkit"
)

// SNSMessage is an Amazon SNS HTTP(S) delivery.
type SNSMessage struct {
	Type             string `json:"Type"`
	MessageId        string `json:"MessageId"`
	Token            string `json:"Token"`
	TopicArn         string `json:"TopicArn"`
	Subject          string `json:"Subject"`
	Message          string `json:"Message"`
	Timestamp        string `json:"Timestamp"`
	SignatureVersion string `json:"SignatureVersion"`
	Signature        string `json:"Signature"`
	SigningCertURL   string `json:"SigningCertURL"`
	SubscribeURL     string `json:"SubscribeURL"`
}

func decodeSNS(in extkit.RawIn) (*SNSMessage, error) {
	var m SNSMessage
	if in.Body == nil {
		return nil, errors.New("no body")
	}
	if err := json.NewDecoder(io.LimitReader(in.Body, 256<<10)).Decode(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

var snsHostRe = regexp.MustCompile(`^sns\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$`)

func validSNSURL(raw string, wantPEM bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !snsHostRe.MatchString(u.Hostname()) || u.Port() != "" {
		return false
	}
	return !wantPEM || strings.HasSuffix(u.Path, ".pem")
}

// stringToSign builds the canonical string SNS signs.
func (m *SNSMessage) stringToSign() string {
	var b strings.Builder
	add := func(k, v string) { b.WriteString(k + "\n" + v + "\n") }
	add("Message", m.Message)
	add("MessageId", m.MessageId)
	if m.Type == "Notification" {
		if m.Subject != "" {
			add("Subject", m.Subject)
		}
		add("Timestamp", m.Timestamp)
		add("TopicArn", m.TopicArn)
		add("Type", m.Type)
		return b.String()
	}
	add("SubscribeURL", m.SubscribeURL)
	add("Timestamp", m.Timestamp)
	add("Token", m.Token)
	add("TopicArn", m.TopicArn)
	add("Type", m.Type)
	return b.String()
}

// VerifySNS checks an SNS message's signature against its signing certificate, which must come from an
// sns.<region>.amazonaws.com host over HTTPS.
func (s *SES) VerifySNS(m *SNSMessage) error {
	if !validSNSURL(m.SigningCertURL, true) {
		return errors.New("untrusted SigningCertURL")
	}
	cert, err := s.snsCert(m.SigningCertURL)
	if err != nil {
		return err
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return errors.New("unexpected SNS key type")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return errors.New("bad signature encoding")
	}
	msg := []byte(m.stringToSign())
	switch m.SignatureVersion {
	case "1":
		h := sha1.Sum(msg)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA1, h[:], sig)
	case "2":
		h := sha256.Sum256(msg)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, h[:], sig)
	}
	return fmt.Errorf("unsupported SignatureVersion %q", m.SignatureVersion)
}

func (s *SES) snsCert(certURL string) (*x509.Certificate, error) {
	if c, ok := s.certs.Load(certURL); ok {
		return c.(*x509.Certificate), nil
	}
	raw, err := s.fetchPEM(certURL)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("bad SNS certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	s.certs.Store(certURL, cert)
	return cert, nil
}

func (s *SES) httpGetPEM(u string) ([]byte, error) {
	resp, err := s.http.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("fetch %s: %s", u, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<10))
}

// HandleSNS verifies and processes one SNS delivery: subscription confirmations are confirmed, SES bounce and
// complaint notifications are raised as mail.feedback/v1 events. It returns how many events it raised.
func (s *SES) HandleSNS(m *SNSMessage) (int, error) {
	if err := s.VerifySNS(m); err != nil {
		return 0, fmt.Errorf("SNS signature: %w", err)
	}
	st, err := load(s.app)
	if err != nil {
		return 0, err
	}
	if topics := st.topics(); len(topics) > 0 && !slices.Contains(topics, m.TopicArn) {
		return 0, errors.New("SNS topic not allowed in the SES settings")
	}

	switch m.Type {
	case "SubscriptionConfirmation":
		if !validSNSURL(m.SubscribeURL, false) {
			return 0, errors.New("untrusted SubscribeURL")
		}
		resp, err := s.http.Get(m.SubscribeURL)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return 0, fmt.Errorf("confirming the subscription: SNS answered %s", resp.Status)
		}
		return 0, s.updateState(func(st *state) {
			st.SubscribedAt = time.Now().UTC()
			st.TopicARN = m.TopicArn
		})
	case "UnsubscribeConfirmation": // the subscription is gone: reports stop, so the proof goes too
		return 0, s.updateState(func(st *state) {
			st.SubscribedAt, st.TopicARN = time.Time{}, ""
			st.VerifiedAt, st.VerifiedHost = time.Time{}, ""
		})
	case "Notification":
		return s.raise([]byte(m.Message))
	}
	return 0, fmt.Errorf("unknown SNS type %q", m.Type)
}
