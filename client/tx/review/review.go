// Package review provides an offline review record for an SDK-encoded unsigned
// transaction. It is not a signing or transaction validation implementation.
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// Context is the caller-supplied signing context, which is not encoded in all
// unsigned transactions. Values must come from the wallet, not an agent.
type Context struct {
	ChainID       string `json:"chain_id"`
	AccountNumber uint64 `json:"account_number,string"`
	Sequence      uint64 `json:"sequence,string"`
	SignMode      string `json:"sign_mode"`
}

// Record preserves the exact input bytes and ordered message type URLs. All
// messages, including unknown ones, require wallet-side interpretation.
type Record struct {
	Version      int      `json:"version"`
	Context      Context  `json:"context"`
	UnsignedJSON []byte   `json:"unsigned_json_base64"`
	MessageTypes []string `json:"message_types"`
	ReviewDigest string   `json:"review_digest"`
}

// Build accepts JSON emitted by a trusted TxJSONEncoder, not untrusted or
// agent-authored JSON. It does not verify transaction semantics or authorize
// signing. The digest binds exact bytes and context, not protobuf sign bytes.
func Build(unsignedJSON []byte, context Context) (Record, error) {
	if context.ChainID == "" || context.SignMode == "" {
		return Record{}, errors.New("chain ID and sign mode are required")
	}
	var tx struct {
		Body *struct {
			Messages []json.RawMessage `json:"messages"`
		} `json:"body"`
		AuthInfo   *json.RawMessage  `json:"auth_info"`
		Signatures []json.RawMessage `json:"signatures"`
	}
	if err := json.Unmarshal(unsignedJSON, &tx); err != nil {
		return Record{}, fmt.Errorf("decode unsigned transaction: %w", err)
	}
	if tx.Body == nil || tx.AuthInfo == nil || len(tx.Body.Messages) == 0 || len(tx.Signatures) != 0 {
		return Record{}, errors.New("expected unsigned transaction with body, auth info, messages and no signatures")
	}
	types := make([]string, 0, len(tx.Body.Messages))
	for i, raw := range tx.Body.Messages {
		var msg struct {
			Type string `json:"@type"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil || msg.Type == "" {
			return Record{}, fmt.Errorf("message %d lacks a valid type URL", i)
		}
		types = append(types, msg.Type)
	}
	// JSON encodes the exact transaction bytes as base64 and the integer fields
	// as strings. A fixed struct avoids ambiguous concatenation boundaries.
	payload, err := json.Marshal(struct {
		Domain  string  `json:"domain"`
		Context Context `json:"context"`
		Bytes   []byte  `json:"bytes"`
	}{"cosmos-sdk/unsigned-review/v1", context, unsignedJSON})
	if err != nil {
		return Record{}, err
	}
	digest := sha256.Sum256(payload)
	return Record{Version: 1, Context: context, UnsignedJSON: append([]byte(nil), unsignedJSON...), MessageTypes: types, ReviewDigest: hex.EncodeToString(digest[:])}, nil
}

// Verify recomputes the digest from current encoder output and wallet context.
// The caller must compare against a digest retained by its trusted review UI.
func Verify(expected string, unsignedJSON []byte, context Context) error {
	if len(expected) != sha256.Size*2 {
		return errors.New("invalid review digest length: " + strconv.Itoa(len(expected)))
	}
	record, err := Build(unsignedJSON, context)
	if err != nil {
		return err
	}
	if record.ReviewDigest != expected {
		return errors.New("unsigned transaction or signing context changed")
	}
	return nil
}
