// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"encoding/json"
	"net/http"
	"strings"
)

// MiddlewareOptions configures authentication dispatch for an HTTP listener.
type MiddlewareOptions struct {
	MTLSOnly      bool
	MTLSSANSuffix string
	JWTValidator  Validator
	APIKeyVal     Validator
	Sessions      *SessionManager
}

// NewMiddleware creates HTTP authentication middleware with strict scheme dispatch.
func NewMiddleware(opts MiddlewareOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if opts.MTLSOnly {
				id, err := ExtractMTLSIdentity(r.TLS, opts.MTLSSANSuffix)
				if err != nil {
					writeAuthError(w, http.StatusUnauthorized, err.Error())
					return
				}
				next.ServeHTTP(w, r.WithContext(ContextWithIdentity(r.Context(), id)))
				return
			}

			authHeader := r.Header.Get("Authorization")
			if authHeader != "" {
				scheme, token, ok := parseAuthScheme(authHeader)
				if !ok {
					writeAuthError(w, http.StatusUnauthorized, "invalid authorization header")
					return
				}
				switch scheme {
				case SchemeBearer:
					if strings.HasPrefix(token, SessionTokenPrefix) {
						if opts.Sessions == nil {
							writeAuthError(w, http.StatusUnauthorized, "session auth disabled")
							return
						}
						id, _, err := opts.Sessions.Validate(token)
						if err != nil {
							writeAuthError(w, http.StatusUnauthorized, "invalid session token")
							return
						}
						ctx := ContextWithSessionToken(ContextWithIdentity(r.Context(), id), token)
						next.ServeHTTP(w, r.WithContext(ctx))
						return
					}
					if opts.JWTValidator == nil {
						writeAuthError(w, http.StatusUnauthorized, "bearer JWT auth disabled")
						return
					}
					id, err := opts.JWTValidator.Validate(r.Context(), token)
					if err != nil {
						writeAuthError(w, http.StatusUnauthorized, "invalid token")
						return
					}
					next.ServeHTTP(w, r.WithContext(ContextWithIdentity(r.Context(), id)))
					return

				case SchemeApiKeyV1:
					if opts.APIKeyVal == nil {
						writeAuthError(w, http.StatusUnauthorized, "api key auth disabled")
						return
					}
					id, err := opts.APIKeyVal.Validate(r.Context(), token)
					if err != nil {
						writeAuthError(w, http.StatusUnauthorized, "invalid api key")
						return
					}
					next.ServeHTTP(w, r.WithContext(ContextWithIdentity(r.Context(), id)))
					return

				default:
					writeAuthError(w, http.StatusUnauthorized, "unsupported auth scheme")
					return
				}
			}

			// Browser session cookie fallback when Authorization header is absent.
			if opts.Sessions != nil {
				if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
					id, _, err := opts.Sessions.Validate(c.Value)
					if err == nil {
						ctx := ContextWithSessionToken(ContextWithIdentity(r.Context(), id), c.Value)
						next.ServeHTTP(w, r.WithContext(ctx))
						return
					}
				}
			}

			writeAuthError(w, http.StatusUnauthorized, "missing credentials")
		})
	}
}

func parseAuthScheme(h string) (scheme, token string, ok bool) {
	idx := strings.IndexByte(h, ' ')
	if idx <= 0 || idx == len(h)-1 {
		return "", "", false
	}
	return h[:idx], h[idx+1:], true
}

func extractSessionTokenFromRequest(r *http.Request) string {
	if tok, ok := SessionTokenFromContext(r.Context()); ok {
		return tok
	}
	if scheme, token, ok := parseAuthScheme(r.Header.Get("Authorization")); ok && scheme == SchemeBearer && strings.HasPrefix(token, SessionTokenPrefix) {
		return token
	}
	if c, err := r.Cookie(SessionCookieName); err == nil && strings.HasPrefix(c.Value, SessionTokenPrefix) {
		return c.Value
	}
	return ""
}

func writeAuthError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
