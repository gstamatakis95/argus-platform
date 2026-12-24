// Who signs people in and who decides about their rights. Everything else about people is core's.

package main

import (
	"context"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"

	"github.com/gstamatakis95/argus-core/ports/identity"
	"github.com/gstamatakis95/argus-core/server"

	"github.com/gstamatakis95/argus-platform/internal/app/cedar"
	"github.com/gstamatakis95/argus-platform/internal/app/cognito"
	"github.com/gstamatakis95/argus-platform/internal/app/config"
)

// signIn adds Cognito or, on a laptop, the stub issuer, which it returns.
func signIn(cfg config.Config, o *server.Options) (*cognito.Stub, error) {
	o.Owners, o.Creators, o.PublicURL = cfg.Owners, cfg.Creators, cfg.PublicURL
	switch cfg.Issuer {
	case "":
		return nil, nil
	case config.StubIssuer:
		stub, err := cognito.NewStub()
		if err != nil {
			return nil, err
		}
		o.Providers = []identity.Provider{stub.Provider()}
		return stub, nil
	}
	o.Providers = []identity.Provider{cognito.New(cfg.Issuer, cfg.ClientID)}
	return nil, nil
}

// rights has Cedar decide in the process. With a policy store Verified Permissions answers too, from its own copy of
// the grants.
func rights(ctx context.Context, cfg config.Config, o *server.Options) error {
	o.Engine = cedar.Local{}
	if cfg.PolicyStore == "" {
		return nil
	}
	aws, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	avp := cedar.AVP{Client: vp.NewFromConfig(aws), StoreID: cfg.PolicyStore}
	o.Engine, o.Follower = cedar.Hybrid{Remote: avp}, avp
	return nil
}
