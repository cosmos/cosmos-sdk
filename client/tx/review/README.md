# Offline unsigned transaction review record

This reference helper is intended for applications where an agent proposes a
transaction and the wallet retains sole control of review and signing. It
does not introduce an LLM dependency, make network calls, access a keyring,
sign, broadcast, or authorize a transaction.

1. Build an unsigned transaction using the existing SDK Factory.
2. Encode the final builder's transaction using the wallet's trusted
   TxConfig.TxJSONEncoder().
3. Call review.Build with the exact resulting bytes and the wallet's chain ID,
   account number, sequence and sign mode.
4. In a trusted wallet UI, decode unsigned_json_base64 and display every message,
   recipient, amount, fee, fee payer/granter, gas limit, memo, timeout and
   extension option. The message_types list is an index, not an authorization
   decision. Unknown messages or unsupported extensions must be reviewed
   separately or rejected by the wallet. Do not use an LLM summary as approval.
5. Retain the review digest in trusted wallet state; regenerate the same
   pre-signing encoder bytes and signing context immediately before proceeding.
   Call review.Verify; on mismatch, discard approval and request a new review.
   Use the same reviewed transaction object, accounting for all signing-time
   preprocessing and any other mutations; otherwise obtain fresh approval.

The versioned, domain-separated SHA-256 digest binds the exact JSON encoder
output and supplied context. It is not a consensus transaction hash, an
authentication token, a signature, a promise of successful execution, or a
digest of final protobuf sign bytes. Even a whitespace change invalidates it.
Account number and sequence serialize as strings; original message amounts
remain untouched in the base64-encoded bytes.

Only use trusted SDK encoder output. This helper checks a minimal shape,
not all protobuf types, address formats, duplicate JSON keys or semantics.
Do not pass raw JSON received from an agent or remote source. It is not a
complete wallet policy engine, and does not implement human approval itself.

Run `go test ./client/tx/review` from the repository root.
