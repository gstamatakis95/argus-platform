// The keys of a demo on Temper. Temper takes no passwords. It trusts an issuer, which is this program here, and reads
// who calls from the tokens that the issuer signs. A real installation has its own sign-in service in this place.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// The names in the tokens. The addresses only have to be the same on both sides, nobody opens them.
const (
	operatorIssuer = "https://operator.argus-demo.invalid/"
	peopleIssuer   = "https://people.argus-demo.invalid/"
	keyID          = "k1"
	agentClient    = "follow-up-agent"
)

// Keys sign for the operator of the server and for the people who use it.
type Keys struct{ operator, people *ecdsa.PrivateKey }

// MakeKeys writes new keys into a folder, and the operator's public key as temper-serve wants it.
func MakeKeys(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	k := Keys{}
	for name, into := range map[string]**ecdsa.PrivateKey{"operator.pem": &k.operator, "people.pem": &k.people} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return err
		}
		text := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o600); err != nil {
			return err
		}
		*into = key
	}
	x, y, err := point(k.operator)
	if err != nil {
		return err
	}
	line := operatorIssuer + "\n" + keyID + "\n" + x + "\n" + y + "\n"
	return os.WriteFile(filepath.Join(dir, "operator-issuer"), []byte(line), 0o600)
}

// ReadKeys reads the keys of a folder.
func ReadKeys(dir string) (*Keys, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	k := &Keys{}
	for name, into := range map[string]**ecdsa.PrivateKey{"operator.pem": &k.operator, "people.pem": &k.people} {
		text, err := root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		block, _ := pem.Decode(text)
		if block == nil {
			return nil, errors.New(name + " holds no key")
		}
		if *into, err = x509.ParseECPrivateKey(block.Bytes); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return k, nil
}

// point gives the two halves of a public key in hex.
func point(k *ecdsa.PrivateKey) (x, y string, err error) {
	raw, err := k.PublicKey.Bytes()
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("%x", raw[1:33]), fmt.Sprintf("%x", raw[33:]), nil
}

// person signs a token for someone who uses the app. The client in the token tells Temper that an agent calls.
func (k *Keys) person(c Caller) (string, error) {
	client := ""
	if c.Agent {
		client = agentClient
	}
	return sign(k.people, claims{Issuer: peopleIssuer, Audience: "records", Subject: c.Name, Client: client})
}

// platform signs a token for the operator.
func (k *Keys) platform() (string, error) {
	return sign(k.operator, claims{Issuer: operatorIssuer, Audience: "platform", Subject: "operator"})
}

// claims are what a token says. The audience is one text and no list.
type claims struct {
	Issuer   string `json:"iss"`
	Audience string `json:"aud"`
	Subject  string `json:"sub"`
	Expires  int64  `json:"exp"`
	Client   string `json:"client_id,omitempty"`
}

// sign makes a token that is good for ten minutes.
func sign(key *ecdsa.PrivateKey, c claims) (string, error) {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", keyID))
	if err != nil {
		return "", err
	}
	c.Expires = time.Now().Add(10 * time.Minute).Unix()
	return jwt.Signed(s).Claims(c).Serialize()
}
