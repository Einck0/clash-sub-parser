package http

import (
	"encoding/json"
	"io"
	"net/http"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
)

type subscriptionFetchResponse struct {
	UserAgent                   string `json:"user_agent"`
	Mode                        string `json:"mode"`
	EffectiveMode               string `json:"effective_mode"`
	EffectiveSource             string `json:"effective_source"`
	ConfiguredProxyEndpoint     string `json:"configured_proxy_endpoint"`
	EffectiveProxyEndpoint      string `json:"effective_proxy_endpoint"`
	CredentialsPresent          bool   `json:"credentials_present"`
	EffectiveCredentialsPresent bool   `json:"effective_credentials_present"`
}

func subscriptionFetchView(settings *domain.Settings, environmentProxy string) (subscriptionFetchResponse, error) {
	configured, credentials := fetch.ProxyEndpoint(settings.SubscriptionFetchProxyURL)
	effectiveURL, err := settings.ResolveSubscriptionFetchProxy(domain.FetchRouteInherit, environmentProxy)
	if err != nil {
		return subscriptionFetchResponse{}, err
	}
	effective, effectiveCredentials := fetch.ProxyEndpoint(effectiveURL)
	effectiveMode := "direct"
	if effectiveURL != "" {
		effectiveMode = "proxy"
	}
	source := settings.SubscriptionFetchMode
	if source == "proxy" {
		source = "settings"
	}
	ua := settings.SubscriptionUserAgent("")
	if err := domain.ValidateSubscriptionUserAgent(ua); err != nil {
		return subscriptionFetchResponse{}, err
	}
	return subscriptionFetchResponse{UserAgent: ua, Mode: settings.SubscriptionFetchMode, EffectiveMode: effectiveMode, EffectiveSource: source,
		ConfiguredProxyEndpoint: configured, EffectiveProxyEndpoint: effective, CredentialsPresent: credentials, EffectiveCredentialsPresent: effectiveCredentials}, nil
}

func settingsGetSubscriptionFetchHandler(cfg RouterConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cfg.SettingsRepository == nil {
			WriteError(w, r, 500, "internal_error", "Settings repository unavailable")
			return
		}
		settings, err := cfg.SettingsRepository.Get(r.Context())
		if err != nil {
			WriteError(w, r, 500, "internal_error", "Cannot read subscription fetch settings")
			return
		}
		view, err := subscriptionFetchView(settings, cfg.EnvironmentFetchProxy)
		if err != nil {
			WriteDomainError(w, r, err)
			return
		}
		WriteSuccess(w, r, 200, view)
	}
}

type subscriptionFetchRequest struct {
	mode             string
	proxy, userAgent *string
}

// Decode explicitly rejects duplicate fields and nulls, so omission alone means retain.
func (req *subscriptionFetchRequest) decode(r *http.Request) error {
	dec := json.NewDecoder(r.Body)
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return domain.NewValidationError("bad_request", "Expected JSON object")
	}
	seen := map[string]bool{}
	mode := ""
	var proxy *string
	clear := false
	for dec.More() {
		token, err = dec.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return domain.NewValidationError("bad_request", "Duplicate request field")
		}
		seen[key] = true
		var value json.RawMessage
		if err = dec.Decode(&value); err != nil {
			return err
		}
		if string(value) == "null" {
			return domain.NewValidationError("bad_request", "Null fields are not supported")
		}
		switch key {
		case "mode":
			err = json.Unmarshal(value, &mode)
		case "user_agent":
			err = json.Unmarshal(value, &req.userAgent)
		case "proxy_url":
			var url string
			err = json.Unmarshal(value, &url)
			proxy = &url
		case "clear_proxy_url":
			err = json.Unmarshal(value, &clear)
		default:
			return domain.NewValidationError("bad_request", "Unknown request field")
		}
		if err != nil {
			return err
		}
	}
	if _, err = dec.Token(); err != nil {
		return err
	}
	var extra any
	if err = dec.Decode(&extra); err != io.EOF {
		return domain.NewValidationError("bad_request", "Unexpected trailing JSON")
	}
	if !seen["mode"] || (clear && proxy != nil) {
		return domain.NewValidationError("bad_request", "Mode is required; clear_proxy_url cannot accompany proxy_url")
	}
	if clear {
		empty := ""
		proxy = &empty
	}
	req.mode, req.proxy = mode, proxy
	return nil
}

func settingsPutSubscriptionFetchHandler(cfg RouterConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cfg.SettingsRepository == nil {
			WriteError(w, r, 500, "internal_error", "Settings repository unavailable")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
		var req subscriptionFetchRequest
		if err := req.decode(r); err != nil {
			WriteError(w, r, 400, "bad_request", "Invalid subscription fetch settings payload")
			return
		}
		if err := cfg.SettingsRepository.UpdateSubscriptionFetch(r.Context(), req.mode, req.proxy, req.userAgent); err != nil {
			if de, ok := domain.AsDomainError(err); ok {
				WriteError(w, r, 400, de.Code, de.Message)
			} else {
				WriteError(w, r, 500, "internal_error", "Cannot save subscription fetch settings")
			}
			return
		}
		if cfg.AuditRepository != nil {
			_ = cfg.AuditRepository.Record(r.Context(), &domain.AuditEvent{ID: domain.MustNewUUIDv7(), ActorKind: domain.ActorKindAdmin, RequestID: GetRequestID(r.Context()), Action: "settings.subscription_fetch.update", Result: domain.AuditResultSuccess, RedactedSummary: "Subscription fetch settings updated", CreatedAt: domain.NowUTC()})
		}
		settingsGetSubscriptionFetchHandler(cfg)(w, r)
	}
}
