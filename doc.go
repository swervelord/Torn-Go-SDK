// Package torn is a typed client for the Torn API (v2, with v1 routing for
// selections that only exist there).
//
//	cfg, err := torn.ConfigFromEnv() // TORN_API_KEY or TORN_API_KEYS
//	if err != nil {
//		log.Fatal(err)
//	}
//	client, err := torn.NewClient(cfg)
//	if err != nil {
//		log.Fatal(err)
//	}
//	me, _, err := client.GetMyProfile(ctx, torn.GetMyProfileParams{})
//
// Operations (GetMyProfile, GetUserProfile, ...) take typed parameter structs
// and return types from package models. Selection tokens (UserSelections,
// FactionSelections, ...) batch several selections of one resource into one
// request, and paginated operations have generated Pager and Items iterators.
//
// The client rotates a pool of keys with immediate failover, keeps each key
// within Torn's 100 requests per minute, retries temporary failures with
// exponential backoff and jitter, and never puts keys in URLs. Decoding is
// tolerant by default: unknown enum values, undocumented members and known
// differences between Torn's spec and its responses never break a response;
// strict validation is opt-in.
//
// The models package describes the current API, compat holds types for
// v1-only and multi-selection payloads, torntest helps you test code that uses
// the client, and tornutil holds Torn link and time helpers.
package torn
