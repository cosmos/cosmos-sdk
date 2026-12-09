// Package review demonstrates an unsigned transaction review record. It has no
// signing, keyring or broadcast operations.
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/cosmos/cosmos-sdk/client"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

type Message struct {
	TypeURL string `json:"type_url"`
	ManualReview bool `json:"manual_review"`
	Decoded json.RawMessage `json:"decoded,omitempty"`
}

type Record struct {
	ChainID string `json:"chain_id"`
	SigningContext string `json:"signing_context"`
	Messages []Message `json:"messages"`
	UnsignedJSON json.RawMessage `json:"unsigned_json"`
	ReviewDigest string `json:"review_digest"`
}

// Build derives the review from the same final builder used for encoding.
// signingContext is an application-defined public context identifier, not a secret.
// The digest binds the unsigned encoding and supplied context; it is not a tx hash
// or a canonical signing digest.
func Build(config client.TxEncodingConfig, builder client.TxBuilder, chainID, signingContext string) (Record, error) {
	var r Record
	if chainID == "" || signingContext == "" || config == nil || builder == nil {
		return r, errors.New("encoding config, builder, chain and public signing context required")
	}
	tx := builder.GetTx()
	sigs, err := tx.GetSignaturesV2()
	if err != nil { return r,err }
	if len(sigs) != 0 { return r,errors.New("expected an unsigned transaction without signature entries") }
	encoder, jsonEncoder := config.TxEncoder(), config.TxJSONEncoder()
	if encoder == nil || jsonEncoder == nil { return r,errors.New("missing transaction encoder") }
	raw, err := encoder(tx)
	if err != nil { return r,err }
	display, err := jsonEncoder(tx)
	if err != nil { return r,err }
	if !json.Valid(display) { return r,errors.New("invalid transaction JSON") }
	r = Record{ChainID:chainID, SigningContext:signingContext, UnsignedJSON:display, Messages:[]Message{}}
	for _, msg := range tx.GetMsgs() {
		m := Message{TypeURL:sdk.MsgTypeURL(msg), ManualReview:true}
		switch v := msg.(type) {
		case *banktypes.MsgSend:
			decoded, err := json.Marshal(struct {
				From string `json:"from"`
				To string `json:"to"`
				Amount sdk.Coins `json:"amount"`
			}{v.FromAddress,v.ToAddress,v.Amount})
			if err != nil { return Record{},err }
			m.Decoded, m.ManualReview = decoded,false
		}
		r.Messages = append(r.Messages,m)
	}
	envelope, err := json.Marshal(struct {
		Domain string `json:"domain"`
		ChainID string `json:"chain_id"`
		Context string `json:"context"`
		Unsigned []byte `json:"unsigned"`
	}{"cosmos-sdk-unsigned-review-v1",chainID,signingContext,raw})
	if err != nil { return Record{},err }
	digest := sha256.Sum256(envelope)
	r.ReviewDigest = hex.EncodeToString(digest[:])
	return r,nil
}
