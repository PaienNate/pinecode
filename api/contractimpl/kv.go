package contractimpl

import (
	"context"
	"strconv"
	"strings"

	"auth/api/contract"
	"auth/api/h"
	"auth/internal/host/kvstore"
	"auth/model"
)

const (
	kvKeyPrefix    = "uikv:"
	kvMaxKeyLength = 512
	kvMaxValueSize = 256 * 1024
	kvMaxBatch     = 500
	kvMaxListLimit = 500
	kvDefaultLimit = 200
)

// kvScope returns the owner namespace for UI KV entries: the signed-in user id,
// or "local" for loopback --no-auth sessions.
func kvScope(ctx context.Context) string {
	if user := h.GetUserInfo(ctx); user != nil && user.ID != "" {
		return user.ID
	}
	return "local"
}

// kvStorageKey namespaces a client key under its owner and escapes glob
// metacharacters so scan patterns cannot match another owner's keys.
func kvStorageKey(scope, key string) string {
	return kvKeyPrefix + scope + ":" + key
}

// kvScanPattern matches every key owned by scope.
func kvScanPattern(scope string) string {
	return kvstore.EscapeGlob(kvKeyPrefix+scope+":") + "*"
}

func validateKVKey(key string) error {
	if key == "" {
		return humaBadRequest("kv key is required")
	}
	if len(key) > kvMaxKeyLength {
		return humaBadRequest("kv key is too long")
	}
	if strings.ContainsRune(key, '\x00') {
		return humaBadRequest("kv key cannot contain NUL")
	}
	return nil
}

func validateKVValue(value string) error {
	if len(value) > kvMaxValueSize {
		return humaBadRequest("kv value is too large")
	}
	return nil
}

func (d Deps) kvList(ctx context.Context, req *contract.KVListRequest) (*contract.KVListResponse, error) {
	kv := model.GetKV()
	if kv == nil {
		return nil, humaUnavailable()
	}
	scope := kvScope(ctx)
	prefix := ""
	cursor := uint64(0)
	limit := kvDefaultLimit
	if req != nil {
		prefix = req.Prefix
		if req.Cursor != "" {
			parsed, err := strconv.ParseUint(req.Cursor, 10, 64)
			if err != nil {
				return nil, humaBadRequest("invalid kv cursor")
			}
			cursor = parsed
		}
		if req.Limit != "" {
			parsed, err := strconv.Atoi(req.Limit)
			if err != nil || parsed <= 0 {
				return nil, humaBadRequest("invalid kv limit")
			}
			limit = min(parsed, kvMaxListLimit)
		}
	}

	pattern := kvScanPattern(scope)
	serverPrefix := kvKeyPrefix + scope + ":"
	items := make([]contract.KVItem, 0)
	next := uint64(0)
	for len(items) < limit {
		want := limit - len(items)
		keys, cursorNext, err := kv.Scan(cursor, pattern, want)
		if err != nil {
			return nil, err
		}
		matched := make([]string, 0, len(keys))
		clientKeys := make(map[string]string, len(keys))
		for _, storageKey := range keys {
			if !strings.HasPrefix(storageKey, serverPrefix) {
				continue
			}
			clientKey := strings.TrimPrefix(storageKey, serverPrefix)
			if prefix != "" && !strings.HasPrefix(clientKey, prefix) {
				continue
			}
			matched = append(matched, storageKey)
			clientKeys[storageKey] = clientKey
		}
		if len(matched) > 0 {
			values, err := kv.GetMany(matched...)
			if err != nil {
				return nil, err
			}
			for _, storageKey := range matched {
				value, ok := values[storageKey]
				if !ok {
					continue
				}
				items = append(items, contract.KVItem{Key: clientKeys[storageKey], Value: string(value)})
			}
		}
		next = cursorNext
		if next == 0 || len(items) >= limit {
			break
		}
		cursor = next
	}

	body := contract.KVListResponseBody{Data: items, Scope: scope}
	if next != 0 {
		cursor := strconv.FormatUint(next, 10)
		body.Cursor.Next = &cursor
	}
	return &contract.KVListResponse{Body: body}, nil
}

func (d Deps) kvSet(ctx context.Context, req *contract.KVSetRequest) (*contract.KVSetResponse, error) {
	kv := model.GetKV()
	if kv == nil {
		return nil, humaUnavailable()
	}
	if req == nil || len(req.Body.Items) == 0 {
		return &contract.KVSetResponse{Body: contract.KVSetResponseBody{Data: contract.KVSetResult{}}}, nil
	}
	if len(req.Body.Items) > kvMaxBatch {
		return nil, humaBadRequest("too many kv items")
	}
	scope := kvScope(ctx)
	items := make(map[string][]byte, len(req.Body.Items))
	for _, item := range req.Body.Items {
		if err := validateKVKey(item.Key); err != nil {
			return nil, err
		}
		if err := validateKVValue(item.Value); err != nil {
			return nil, err
		}
		items[kvStorageKey(scope, item.Key)] = []byte(item.Value)
	}
	if err := kv.SetMany(items, 0); err != nil {
		return nil, err
	}
	return &contract.KVSetResponse{Body: contract.KVSetResponseBody{Data: contract.KVSetResult{Written: len(items)}}}, nil
}

func (d Deps) kvDelete(ctx context.Context, req *contract.KVDeleteRequest) (*contract.KVDeleteResponse, error) {
	kv := model.GetKV()
	if kv == nil {
		return nil, humaUnavailable()
	}
	if req == nil || len(req.Body.Keys) == 0 {
		return &contract.KVDeleteResponse{Body: contract.KVDeleteResponseBody{Data: contract.KVDeleteResult{}}}, nil
	}
	if len(req.Body.Keys) > kvMaxBatch {
		return nil, humaBadRequest("too many kv keys")
	}
	scope := kvScope(ctx)
	keys := make([]string, 0, len(req.Body.Keys))
	for _, key := range req.Body.Keys {
		if err := validateKVKey(key); err != nil {
			return nil, err
		}
		keys = append(keys, kvStorageKey(scope, key))
	}
	if err := kv.Del(keys...); err != nil {
		return nil, err
	}
	return &contract.KVDeleteResponse{Body: contract.KVDeleteResponseBody{Data: contract.KVDeleteResult{Deleted: len(keys)}}}, nil
}
