// Package opensearch opens core's OpenSearch index (ports/search/opensearch) for the platform. It adds the one thing
// that core leaves to its host: ?aws=<region> in the URL signs every request with the process's IAM role, as Amazon
// OpenSearch Service wants it.
package opensearch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/gstamatakis95/argus-knowledge-base/ports/search/opensearch"
)

// Open reads the URL. The cluster is first asked when something is written or searched.
func Open(ctx context.Context, raw string) (*opensearch.Index, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the search URL does not parse")
	}
	q := u.Query()
	region := q.Get("aws")
	q.Del("aws")
	u.RawQuery = q.Encode()
	if region == "" {
		return opensearch.Open(u.String(), opensearch.Options{})
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return opensearch.Open(u.String(), opensearch.Options{Sign: signer(cfg.Credentials, region)})
}

// signer signs requests for Amazon OpenSearch Service.
func signer(creds aws.CredentialsProvider, region string) opensearch.Signer {
	s := v4.NewSigner()
	return func(ctx context.Context, req *http.Request, body []byte) error {
		c, err := creds.Retrieve(ctx)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		req.Header.Set("X-Amz-Content-Sha256", hash)
		return s.SignHTTP(ctx, c, req, hash, "es", region, time.Now())
	}
}
