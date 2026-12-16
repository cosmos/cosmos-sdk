# ADR 034: Account Rekeying

## Changelog

* 30-09-2020: Initial Draft
* 09-12-2026: Revised against the current codebase. Adds proof of possession for the new key, the ante handler rule, reverse-index state, rotation events, queries, client support, and the places that derive an address from a pubkey. Motivated by multisig membership changes and migration to ML-DSA-65.

## Status

PROPOSED

## Abstract

Account rekeying is a process that allows an account to replace its authentication pubkey with a new one while keeping its address.

## Context

Currently, in the Cosmos SDK, the address of an auth `BaseAccount` is based on the hash of the public key.  Once an account is created, the public key for the account is set in stone, and cannot be changed.  This can be a problem for users, as key rotation is a useful security practice, but is not possible currently.  Furthermore, as multisigs are a type of pubkey, once a multisig for an account is set, it cannot be updated.  This is problematic, as multisigs are often used by organizations or companies, who may need to change their set of multisig signers for internal reasons.

Transferring all the assets of an account to a new account with the updated pubkey is not sufficient, because some "engagements" of an account are not easily transferable.  For example, in staking, to transfer bonded Atoms, an account would have to unbond all delegations and wait the three-week unbonding period.  Even more significantly, for validator operators, ownership over a validator is not transferable at all, meaning that the operator key for a validator can never be updated, leading to poor operational security for validators.

### Context (2026)

Several properties of the current SDK shape this design:

* The ante handler enforces `hash(pubkey) == address`. `SetPubKeyDecorator` (`x/auth/ante/sigverify.go`, line 100) rejects any tx whose signer pubkey does not hash to the signer address, even when the account already has a pubkey stored. Signature verification itself (`SigVerificationDecorator`) already uses the stored pubkey, so only the `SetPubKeyDecorator` check stands in the way.
* `BaseAccount.Validate` (`x/auth/types/account.go`), the default mempool's signer extraction (`types/mempool/signer_extraction_adapter.go`, `types/mempool/sender_nonce.go`) and client signing (`client/tx/tx.go`) all derive an account address from a pubkey.
* ML-DSA-65 (FIPS 204) is supported for account keys ([#26472](https://github.com/cosmos/cosmos-sdk/pull/26472)). Existing secp256k1 accounts, and validator operators in particular, need a way to move to a post-quantum key without moving funds or unbonding. Multisigs that mix secp256k1 and ML-DSA-65 keys are a natural migration step, and they too need membership changes.
* `x/staking` supports validator consensus key rotation (`MsgRotateConsPubKey`). It covers consensus keys only. The operator account key remains fixed, which is the gap this ADR closes.

## Alternatives

* **Move funds to a new account.** Doesn't work for bonded stake, vesting schedules, validator ownership or anything else keyed by address (see Context).
* **Rekey without a proof of possession.** A typo or wrong key permanently locks the account, including staked funds and validator ownership, and an account can bind itself to a key someone else controls, which confuses attribution.
* **Allow rekeying through authz, group or gov.** This would let a grantee or a module take over the granter's account.

## Decision

We add a feature to `x/auth` that lets an account replace the public key associated with it while its address stays the same.

This works because `BaseAccount` stores the account's public key in state. Signature verification uses the stored key, so the key does not need to hash to the address once it is set.

### 1. Message

```protobuf
service Msg {
  rpc RotatePubKey(MsgRotatePubKey) returns (MsgRotatePubKeyResponse);
}

message MsgRotatePubKey {
  option (cosmos.msg.v1.signer) = "address";
  option (amino.name)           = "cosmos-sdk/MsgRotatePubKey";

  string              address       = 1 [(cosmos_proto.scalar) = "cosmos.AddressString"];
  google.protobuf.Any new_pub_key   = 2 [(cosmos_proto.accepts_interface) = "cosmos.crypto.PubKey"];
  // rotate_height is the height whose EndBlocker executes the rotation. 0 means the current height.
  uint64              rotate_height = 3;
  // proof is the proto encoding of cosmos.tx.signing.v1beta1.SignatureDescriptor.Data.
  bytes               proof         = 4;
}

message MsgRotatePubKeyResponse {}
```

`MsgRotatePubKey` is signed by the account's current key, like any other tx from the account. `rotate_height` may be at most the current height plus `pub_key_change_max_delay`. An account has at most one pending rotation, and a new `MsgRotatePubKey` replaces it. `proof` holds the proto encoding of `cosmos.tx.signing.v1beta1.SignatureDescriptor.Data`. It is kept as opaque bytes to avoid putting a oneof through the aminojson encoder.

The actual rotation is performed in the EndBlocker of the `rotate_height` which must be equal to or greater than the height at which the transaction is executed on chain. A rotate height of `0` executes on the block in which the transaction lands.

### 2. Proof of possession is required

A wrong key means permanent loss of the account, including staked funds and validator ownership. Binding an account to a key you don't control also confuses attribution. The new key must therefore sign a proof.

The new key signs a `RotatePubKeyProofDoc`:

```protobuf
// RotatePubKeyProofDoc is signed by the new key to prove possession. It has no
// signer option and no Msg service, so it can never execute.
message RotatePubKeyProofDoc {
  option (amino.name) = "cosmos-sdk/RotatePubKeyProofDoc";

  string              chain_id       = 1;
  uint64              account_number = 2;
  string              address        = 3 [(cosmos_proto.scalar) = "cosmos.AddressString"];
  google.protobuf.Any new_pub_key    = 4 [(cosmos_proto.accepts_interface) = "cosmos.crypto.PubKey"];
}
```

The doc is signed like a tx containing it as its only message, in any sign mode the chain supports. Clients build the exact tx data below and hand it to the wallet's raw sign-doc API (for example `signDirect` with these body and auth-info bytes, or `signAmino` with this sign doc). A wallet's normal tx builder adds signer infos and would produce different bytes. The sign bytes for each signature in the proof are what the app's sign mode handler (`TxConfig.SignModeHandler()`) returns for that signature's mode, given:

* `TxData`: a body whose only message is `Any(doc)`, with an empty memo, no timeout and no extension options, and an `AuthInfo` holding only a fee with no coins and zero gas. `signer_infos` is empty, so the bytes don't depend on how a multisig's signatures are later combined.
* `SignerData`: the actual `chain_id`, account number `0`, sequence `0`, the new key, and the bech32 encoding of `new_pub_key.Address()`. For a multisig new key, `SignerData` holds the multisig's address and key, as in a multisig tx, while each member's wallet call selects the member's own key.

For `SIGN_MODE_DIRECT` the body and auth-info bytes are the deterministic proto encoding (fields in field-number order, default values omitted) of the tx data above. Both `Any`s use the SDK's slash-prefixed type URLs: `/cosmos.auth.v1beta1.RotatePubKeyProofDoc` for the message and the key's usual URL (e.g. `/cosmos.crypto.secp256k1.PubKey`) for `new_pub_key`. The `AuthInfo` contains a present but empty `Fee` message. The verifier uses `msg.new_pub_key` as normalized by the SDK's interface unpacking, which re-encodes it with `codectypes.NewAnyWithValue`, multisig subkeys included, before the handler runs. Signers must encode the key the same way. A golden test pins these bytes.

These values are fixed so the signer and the chain build the same bytes. The chain does not rely on them for safety. The doc's `chain_id` (the current chain ID), `account_number` (the target account's stored account number) and `address` (`MsgRotatePubKey.address`) bind the proof to one account on one chain, so a proof made for one account or chain is rejected for another. The doc is never executable because it has no signer option, no `Msg` service and no router entry.

A sign mode whose handler can't build bytes for this tx fails the proof. For example, `SIGN_MODE_DIRECT_AUX` needs the message's signers.

The doc has no freshness component such as the account sequence or the current pubkey, so proofs are reusable by design. A proof made for key K on account A stays valid after A rotates away from K, and the account's current key holder can later rotate A back to K without asking K's owner to sign again. The impact is low: only the current key holder can submit `MsgRotatePubKey`, and the proof only shows that K's owner once agreed to control A. Wallets that care about this should treat a past proof as standing consent.

For a single key, the proof is a `SingleSignatureData` verified with `new_pub_key.VerifySignature`. For a multisig new key, the proof is a `MultiSignatureData` that meets the new key's threshold, verified with `LegacyAminoPubKey.VerifyMultisignature`. Each signature's mode selects its sign bytes, so members of a multisig may use different modes. A multisignature proof may nest at most 2 `MultiSignatureData` levels, matching the limit on the new key's multisig nesting.

### 3. Accepted new key types

The accepted types match what `DefaultSigVerificationGasConsumer` accepts:

* `secp256k1`, `secp256r1`, `ed25519`, `mldsa65`;
* `LegacyAminoPubKey` (multisig) built from those types, except that `secp256r1` is accepted only as a top-level key. The amino codec `LegacyAminoPubKey.Address()` uses does not register `secp256r1`, so a multisig holding one cannot compute its address.

A multisig may contain multisigs, but those may not: at most 2 levels of multisig (`MaxSignatureTreeDepth`), and at most 32 direct subkeys per multisig (`MaxSignatureTreeBreadth`). These are the limits the ante handler's `flattenSignatures` enforces on every tx signature, and both it and the rekey check use the same constants. Without them an account could rotate to, e.g., a 1-of-1 of a 1-of-1 of a 1-of-1, whose signatures the ante handler always rejects, and then could never sign again, not even to rotate back.

`CountSubKeys(new_pub_key) <= Params.TxSigLimit` must hold, so the account can't lock itself out by adopting a key it can never sign with.

An app whose `SigGasConsumer` rejects some of these types must reject the same types for rekeying, or an account could rotate to a key the ante handler never accepts. The `AccountKeeper` option `WithRekeyPubKeyCheck` adds an app-supplied check that runs after the built-in validation and before the rotation is charged. It can only narrow the accepted types.

The handler rejects `ModuleCredential`, `secp256k1eth`, a nil key, and a key that `Equals` the current one.

### 4. Who can rekey

An account can rekey only if all of the following hold, both when `MsgRotatePubKey` is handled and when the rotation executes:

* it is not an `sdk.ModuleAccountI`;
* its stored pubkey is not nil when the handler runs;
* its stored pubkey is not a `*ModuleCredential`.

That excludes gov, group policies and other module-derived accounts. The non-nil rule also excludes accounts that never had a key, such as CosmWasm contract accounts and ibc-go interchain accounts. Those are not `ModuleAccountI` and have a nil stored pubkey, but they can still dispatch messages as themselves (a contract forwarding `Any` or Stargate messages, or an ICA host whose `AllowMessages` includes `MsgRotatePubKey`). Without the rule, such a dispatch could bind the account to an attacker's key, and the attacker could then sign txs for it directly, bypassing the contract logic or controller. Legitimate user signers lose nothing: `SetPubKeyDecorator` stores the signer's pubkey earlier in the same tx, so by the time the handler runs their stored pubkey is set.

`MsgRotatePubKey` must also be the only message in its tx and must run as that tx's top-level message, so the account's current key signed it directly. This rejects bundling it with other messages and dispatching it from gov, group, authz, contracts or an app's own dispatcher. The check lives only in `x/auth`, in an ante decorator and the handler (see the ante handler rule below), so other modules need no changes.

### 5. Ante handler rule

In `SetPubKeyDecorator`:

* If the signer account already has a stored pubkey, a non-nil tx pubkey must `Equals` it. Otherwise the tx fails with `ErrInvalidPubKey`. A nil tx pubkey is allowed, as today.
* If no pubkey is stored, the existing `pk.Address() == signer` check still applies, and the pubkey is set on the account as today.

Both checks run under the same conditions as today's address check: only when `simulate` is false and `ctx.IsSigverifyTx()` is true. In simulate mode a nil tx pubkey is replaced with a placeholder secp256k1 key that would not `Equals` a rekeyed account's stored key, so applying the check there would break gas estimation. The checks do run in `CheckTx`, `RecheckTx` and `FinalizeBlock`, because `SetPubKeyDecorator` is not skipped on recheck.

`SigVerificationDecorator` already verifies signatures against the stored pubkey, so it needs no change.

A `RotatePubKeyDecorator` rejects a tx that contains `MsgRotatePubKey` alongside any other message. For a tx whose only message is `MsgRotatePubKey`, it puts a one-time authorization for that message in the context with `ctx.WithValue`. Baseapp runs messages with the context the ante handler returns. The handler requires the authorization to name the message it is handling and not to have been used, and marks it used, so it succeeds only as the tx's top-level message and only once. Otherwise it fails with `ErrRotateNotTopLevel`. A post-handler or anything else that dispatches the message again with the same context finds the authorization used. A nested dispatch, such as a `MsgExec` or a gov proposal executed in an EndBlocker, runs without the value. Apps with a custom ante chain must include the decorator, or every rotation fails.

In simulate mode, `ConsumeTxSizeGasDecorator` sizes each missing signature from the signer's stored pubkey (falling back to the tx pubkey, then to the secp256k1 placeholder), so a gas estimate for an account rekeyed to an ML-DSA-65 key, or to a multisig of them, covers the larger signature. Gas outside simulate mode is unchanged.

The old key stays valid until the rotation executes. If it executes, that is at the end of block `rotate_height`, after that block's txs, and the new key is required from block `rotate_height + 1`. If the EndBlocker drops it, the old key stays. After a rotation executes, txs signed by the old key fail. This covers an ordered tx with sequence `n+1` that was signed before the rotation, and unordered txs. Such txs fail in `FinalizeBlock` with no state change. An old-key tx that carries its pubkey fails the `Equals` check on the first `RecheckTx` after the rotation and is evicted from the mempool. An old-key tx that omits its pubkey passes `SetPubKeyDecorator`, and `SigVerificationDecorator` skips signature verification on recheck, so it may sit in the mempool until it is included and fails or until it expires.

### 6. State

New state in the `acc` store:

* `RekeyIndex`, an index in `AccountsIndexes` alongside `Number`, stored as a `collections.KeySet[collections.Pair[sdk.AccAddress, sdk.AccAddress]]` at prefix `92`. `Accounts` updates it whenever an account is set or removed. It holds (natural address of the current key, account), and only while the account has a key that is not a `ModuleCredential` and whose natural address differs from the account. Rotating back to a key whose natural address *is* the account removes the index entry.
* `PendingRotations`, a `collections.IndexedMap` keyed by `collections.Pair[uint64, sdk.AccAddress]` (rotate height, account) and holding the new key, at prefix `93`. A unique index on the account, at prefix `94`, keeps one pending rotation per account and serves queries. The EndBlocker iterates the current height's prefix.

`RekeyIndex` is filled as each account is set rather than read from genesis. `PendingRotations` is exported and imported in the auth genesis. For a zero-height export, the app's export preparation (`prepForZeroHeightGenesis` in SimApp) rewrites each rotate height as its remaining delay from the last committed height, before it resets the context height.

Past keys are not kept in state. Each rotation emits a `change_pubkey` event, so the rotation history comes from indexers that collect those events, or from full nodes that retain the transaction and block results. An account rotates at most once per block, so an account query at a past height on a node that keeps old state gives the key used for the next block's txs.

The handler preserves the account's concrete type (for example a vesting account stays a vesting account with the same schedule), its account number and its sequence.

### 7. Params (auth consensus version 7 -> 8)

```protobuf
message Params {
  // ... existing fields 1-6 ...
  bool   pub_key_change_enabled   = 7;
  uint64 pub_key_change_cost      = 8;
  uint64 pub_key_change_max_delay = 9;
}
```

* `pub_key_change_enabled` defaults to `false`, and the 7 -> 8 migration sets it to `false`. The migration also sets `pub_key_change_max_delay` to its default. Governance enables it with `MsgUpdateParams`.
* `pub_key_change_cost` defaults to `50000` gas and must be non-zero. The handler charges it on top of normal tx byte and store write gas.
* `pub_key_change_max_delay` is the most blocks `rotate_height` may be ahead of the current height. It defaults to `100000`.

An account that has rekeyed cannot be pruned automatically, because recreating its address would need the original pubkey, which the owner may no longer have. The SDK does not prune accounts today, but `PubKeyRotateCost` compensates for this externality. A future `MsgDeleteAccount` could let rekeyed accounts prune themselves for a gas refund.

```go
ctx.GasMeter().ConsumeGas(params.PubKeyRotateCost, "change pubkey")
```

The handler checks, in order: the param is enabled (`ErrPubKeyRotateDisabled`); the account exists and may rekey (`ErrAccountNotRekeyable`); the new key is acceptable (`ErrInvalidNewPubKey`); `rotate_height` is in range (`ErrInvalidRotateHeight`). It then consumes `PubKeyRotateCost` gas, before the proof is decoded, so a tx whose proof fails still pays for the signature verification it caused. Next it checks that the proof is valid for the proof doc (`ErrInvalidPubKeyProof`) and runs the registered `PubKeyRotateHooks`. Hooks let modules reject a change that would violate an invariant involving the account's current authentication key.

A `rotate_height` of `0` resolves to the current height. The handler then stores the rotation in `PendingRotations`, replacing any pending rotation for the account (it looks the old entry up through the account index and removes it before inserting the new one), and emits a `change_pubkey_scheduled` event with attributes `address`, `new_pubkey` and `rotate_height`.

`x/auth` gains an EndBlocker, so apps must add `auth` to `OrderEndBlockers` after `gov` and after any module whose EndBlocker changes state that `PubKeyRotateHooks` check. At the end of block `rotate_height` it removes each rotation scheduled for that height and checks again that the param is enabled, the account may rekey, the new key is still acceptable with the current params, and the hooks succeed, because the state they depend on may have changed since the message was handled. If a check fails, the rotation is dropped and a `change_pubkey_dropped` event with `address`, `new_pubkey` and the error is emitted. Otherwise it executes the rotation. The EndBlocker consumes no gas, so `PubKeyRotateCost` covers writing and removing the pending entry. Disabling the param does not remove pending rotations; they are dropped when they come due.

Executing a rotation sets the new pubkey and saves the account, which updates `RekeyIndex`. It emits a `change_pubkey` event with attributes `address`, `old_pubkey`, `old_pubkey_address`, `new_pubkey` and `new_pubkey_address`. The pubkeys are the proto JSON of their `Any`, so the event alone is enough to verify signatures made with either key.

### 8. Queries

```protobuf
service Query {
  // RekeyedAccounts returns the accounts whose current key's natural address is `address`.
  rpc RekeyedAccounts(QueryRekeyedAccountsRequest) returns (QueryRekeyedAccountsResponse);
  // PendingRotation returns the account's pending rotation, if any.
  rpc PendingRotation(QueryPendingRotationRequest) returns (QueryPendingRotationResponse);
}
```

A wallet that recovers from a mnemonic derives the key's natural address, checks the account at that address, and calls `RekeyedAccounts` to find the accounts at other addresses that the key now controls. `RekeyedAccounts` is for discovery. A wallet should show discovered accounts and require the user to explicitly select one, for example through `keys set-account`, before adopting it or offering it as a funding destination.

### 9. Remove address-from-pubkey derivations

Every place that derives an account address from a pubkey must stop doing so:

* `BaseAccount.Validate` drops its `pubkey.Address() == address` check, so a genesis account's stored pubkey need not hash to its address.
* The default mempool (`types/mempool/signer_extraction_adapter.go`, `types/mempool/sender_nonce.go`) keys senders by `GetSigners()` instead of `sig.PubKey.Address()`. Otherwise a rekeyed account's nonces split across two "senders", and a tx that omits its pubkey dereferences nil.
* Client signing in `client/tx/tx.go` stops deriving `SignerData.Address` from the pubkey.
* `SignTx` in `x/auth/client/tx.go`, used by `tx sign` and `tx sign-batch` with `--from`, resolves the signer the same way as `--from` instead of using `pubKey.Address()`, and uses that account for its signer check and its account lookup. Online `sign-batch` fetches the account number and sequence before calling `SignTx`, and uses the same resolved account for that lookup. Otherwise offline signing for a rekeyed account fails with `ErrorInvalidSigner`.
* `x/bank` and `enterprise/group` simulations compare account addresses, rather than pubkeys, when selecting a different account.
* `enterprise/poa` still derives consensus addresses from consensus keys. When enforcing that operator and consensus keys differ, however, it compares the proposed consensus key with both the operator address and the operator account's stored current pubkey. Its auth rekey hook preserves that invariant when an operator changes its authentication key.
* `client/v2/autocli/flag/address.go` accepts a pubkey in place of an address only for consensus addresses, which are not accounts and are not affected. Account address flags accept an address or a key name, and a key name resolves to the key's own address. A key name given for the signer, whether through `--from`, a positional argument or a custom signer flag, resolves to the account recorded for the key on the current chain, if any, and `--signer-address` overrides it. `server/start.go` derives validator consensus addresses from consensus keys, which this ADR does not affect.

### 10. Client

The keyring records rekeys. A keyring `Record` gains `map<string, string> accounts`, mapping a chain ID to the account the key controls on that chain. When `--from <name>` picks the signer, the client uses the entry for its chain ID, or the key's natural address if there is none, so the key signs for the rekeyed account with no extra flags. `Record.GetAddress()`, the keyring's address lookup and key-name resolution for other address arguments keep using the natural address. Once the rotation has executed, `tx auth change-pubkey` removes the old key's entry if it points to the rotated account and the account's on-chain pubkey is no longer the old key. If the account's on-chain pubkey is still the new key, it also adds an entry to the new key's record, when that key is in the local keyring and has no entry for the chain yet. If the tx fails, `change-pubkey` reports its error and stops. Otherwise it reads the results of block `rotate_height` once it is committed: it updates the keyring on a `change_pubkey` event for the account whose `new_pubkey` is its key, and reports a `change_pubkey_dropped` event for the account and key, and otherwise reports that its rotation was replaced, all without changing the keyring. When the resolved height is the block that included the tx, as it always is for `0`, this always happens. For a later height it happens only with `--wait`, which polls until the block is committed; without it, the command returns after the tx commits and leaves the keyring unchanged. `keys set-account <name> <address>` adds it for the current chain by hand, for example after recovering a key from its mnemonic and finding its account with `RekeyedAccounts`.

A new `--signer-address` flag overrides the recorded account for one command, for example for a key that controls several accounts. When it is set, the tx factory uses it for `SignerData.Address` and for the account lookup instead of `pubKey.Address()`. `gentx` resolves the signer the same way, using the genesis chain ID, and uses the resolved account for the genesis balance check and as the validator operator address. Without the flag, `--from` uses the recorded account or the natural address. `client/v2` autocli tx commands register the flag too, and also set it as the msg signer, including when the signer is given as a positional argument or custom flag.

An account rekeyed to a multisig spends with the usual multisig flow, with the account recorded on the multisig's keyring record (or `--signer-address` passed to each step). `--multisig` and the multisig key argument of `multisign` and `multisign-batch` resolve the account the same way as `--from`: `sign` or `sign-batch` with `--multisig`, then `multisign` or `multisign-batch`. The members' signatures and the combined signature are then made and checked for the rekeyed account, not for the multisig key's own address. `tx validate-signatures` accepts a signature whose pubkey does not hash to its signer when the signer's stored pubkey is that key; in `--offline` mode, where it cannot check, it prints a warning instead. As for any multisig, this flow supports only `SIGN_MODE_LEGACY_AMINO_JSON`: a `SIGN_MODE_DIRECT` sign doc commits to the `AuthInfo`, which differs between what each member signs and the combined tx.

The CLI adds:

* `tx auth sign-rekey-proof [account-address] [new-pubkey-json] --from <key> [--sign-mode <mode>]`, which writes a single signature JSON over the proof doc. Each member of a multisig new key runs it.
* `tx auth change-pubkey [account-address] [new-pubkey-json] --proof <file>[,<file>...] --from <current-key> [--rotate-height <height>] [--wait]`, which combines multiple proof files into a `MultiSignatureData` and updates the keyring as described above.
* `keys set-account <name> <address>`, which records the account a key controls on the current chain.

### Non-goals

These are separate tracks:

* A "quantum emergency" migration path for accounts whose secp256k1 key is already compromised.
* Changing a validator's operator address. It is not needed: the operator address stays fixed and its key becomes rotatable.

## Consequences

### Backwards Compatibility

This is state machine breaking. `x/auth` moves from consensus version 7 to 8 with a params migration, and the ante handler rule changes. The feature is off until governance enables it.

### Positive

* Users and validator operators can rotate keys, which is better operational security.
* Organizations and groups can add and remove multisig signers without moving funds.
* Accounts and validator operators can move from secp256k1 to ML-DSA-65, or to a mixed post-quantum multisig, without moving funds or unbonding.

### Negative

Breaks the current assumed relationship between address and pubkey as H(pubkey) = address. This has a couple of consequences.

* Indexers and wallets can no longer derive an account's address from its pubkey. They must check a key's natural account and use `RekeyedAccounts` to find the other accounts it controls, and `change_pubkey` events to know which key was active when.
* Off-chain verifiers that accept a signature when `pubkey.Address() == signer`, such as [ADR-036](./adr-036-arbitrary-signature.md) verifiers, accept a key exactly when its natural address is the account, regardless of the account's stored key. So they keep accepting such a key after the account rotates away from it, and reject the account's current key when its natural address differs. A rotation applies only on the chain where it is committed, so control of the same address can differ between chains.
* Wallets that support this feature are more complicated. For example, after a rekey, the keyring must record the account on the new key's record for that chain, because the key's natural address is no longer the account.
* Accounts with zero balance that have rekeyed cannot be pruned automatically.
* Txs signed by the old key before a rotation can sit in the mempool until they fail at inclusion or expire.
* Rotation does not revoke authz grants, feegrants or the distribution withdraw address set on the account. An account rotated away from a compromised key, or adopted after another holder controlled it, should have these reviewed.

### Neutral

* While the purpose of this is intended to allow the owner of an account to update to a new pubkey they own, this could technically also be used to transfer ownership of an account to a new owner.  For example, this could be used to sell a staked position without unbonding or an account that has vesting tokens.  However, the friction of this is very high as this would essentially have to be done as a very specific OTC trade. Furthermore, additional constraints could be added to prevent accounts with Vesting tokens to use this feature.
* Will require that PubKeys for an account are included in the genesis exports.

## References

* https://www.algorand.com/resources/blog/announcing-rekeying
* [ADR-036: Arbitrary Message Signature Specification](./adr-036-arbitrary-signature.md)
* [#26472](https://github.com/cosmos/cosmos-sdk/pull/26472): ML-DSA-65 support for account keys
