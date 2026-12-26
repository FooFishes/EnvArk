package identity

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
)

func registerLanguage(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "setLanguage", Method: http.MethodPut, Path: "/me/language",
		Summary: "Set the language of the console and of mails",
		Tags:    []string{"me"}, DefaultStatus: http.StatusNoContent, Security: httpapi.BrowserAuth,
	}, s.setLanguage)
}

// SetLanguageInput is the language the caller reads.
type SetLanguageInput struct {
	Body struct {
		Language string `json:"language" enum:"en,zh-CN"`
	}
}

func (s *Service) setLanguage(ctx context.Context, in *SetLanguageInput) (*struct{}, error) {
	p := auth.FromContext(ctx)
	if err := s.DB.SetUserLanguage(ctx, gen.SetUserLanguageParams{ID: p.UserID, Language: in.Body.Language}); err != nil {
		return nil, apierr.Internal(err)
	}
	return nil, nil
}
