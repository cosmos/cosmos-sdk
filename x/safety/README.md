---
sidebar_position: 1
---

# `x/safety`

## Abstract

`x/safety` stops chosen msg types from executing while the chain keeps
producing blocks, with no software upgrade. One operator address disables ("trips") msgs by exact type
URL, proto package prefix or `*` in a single tx, and the authority (governance
by default) or the operator re-enables ("resets") them. It replaces
`contrib/x/circuit`. The design and its alternatives are in
[ADR 077](../../docs/architecture/adr-077-x-safety.md).

## Contents

* [Concepts](#concepts)
    * [Roles](#roles)
    * [Patterns](#patterns)
    * [Protected set](#protected-set)
    * [Wrapper set](#wrapper-set)
    * [Enforcement](#enforcement)
    * [Gas](#gas)
    * [Direct callers](#direct-callers)
* [State](#state)
* [Messages](#messages)
* [Events](#events)
* [Queries](#queries)
* [Genesis](#genesis)
* [Wiring](#wiring)
* [Operating](#operating)
    * [Incident runbook](#incident-runbook)
    * [Gov resets](#gov-resets)
    * [Compromised operator](#compromised-operator)
    * [Before an incident](#before-an-incident)
    * [Commands](#commands)
* [IBC, EVM and wasm](#ibc-evm-and-wasm)
* [Known gaps](#known-gaps)
* [Changes from x/circuit](#changes-from-xcircuit)

## Concepts

### Roles

| Role | Stored in | Can |
| --- | --- | --- |
| authority | `params.authority`, defaults to the gov module account | update params, reset any disabled pattern |
| operator | `params.operator`, empty means no operator | trip and reset patterns covered by `params.scope` |

The authority check uses `sdk.ValidateAuthority`. Without the consensus
`AuthorityParams` override, `params.authority` is the authority, and the
current authority hands the role to a new address with `MsgUpdateParams`.
When a chain sets the override, the override account is the authority and
`params.authority` has no effect.

The authority cannot trip. To let governance trip directly, set the operator
to the authority's address.

Either role may act through an authz grantee or a group policy; see
[Wrapper set](#wrapper-set) and [Exact wrapper trips](#exact-wrapper-trips).

### Patterns

| Form | Example | Matches |
| --- | --- | --- |
| `*` | `*` | every msg |
| prefix | `/cosmos.bank.*` | every msg whose type URL starts with `/cosmos.bank.` |
| exact | `/cosmos.bank.v1beta1.MsgSend` | that msg type URL |

A prefix is a leading `/`, one or more dot-separated proto identifiers, then
`.*`. It matches at segment boundaries: `/cosmos.bank.*` covers
`/cosmos.bank.v1beta1.MsgSend` but not `/cosmos.banking.v1.MsgX`. A pattern is
at most 256 bytes.

A scope entry `S` covers a pattern `P` when `S` is `*`, `S` equals `P`, or `S`
is a prefix `X.*` and `P` starts with `X.`. Only `*` covers `*`.

### Protected set

Always allowed, whatever the disabled list contains:

* every type URL under `/cosmos.safety.`
* every type URL under `/cosmos.gov.`
* every type URL under `/cosmos.upgrade.`
* `/cosmos.consensus.v1.MsgUpdateParams`

The set is hardcoded. A `*` trip leaves it running.

### Wrapper set

These msgs run other msgs, and the router checks each msg they dispatch:

* `/cosmos.authz.v1beta1.MsgExec`
* `/cosmos.group.v1.MsgSubmitProposal`
* `/cosmos.group.v1.MsgVote`
* `/cosmos.group.v1.MsgExec`

Only an exact disabled entry for its own URL blocks a wrapper. `*` and prefix
entries such as `/cosmos.authz.*` do not, in `IsAllowed`, in the check
BaseApp runs before the ante handler, or when `MsgTrip` checks what a pattern
blocks. Under `*` a wrapper
runs, and the router admits the msgs it dispatches from the protected set and
the other wrappers and refuses the rest. A wrapper dispatched this way still
writes state: under `*`, authz `MsgExec` runs a granted group `MsgVote`, and
the group counts the vote.

The operator trips a wrapper by its exact URL when its scope covers that URL;
`*` and `/cosmos.authz.*` both cover `/cosmos.authz.v1beta1.MsgExec`.

Group `MsgSubmitProposal` and `MsgVote` with `exec` set to `EXEC_TRY` run the
group's vote and exec without a group `MsgVote` or `MsgExec` reaching the
router. To stop group proposals from executing, trip all three group wrappers.

To cut off a compromised grantee that trips with the operator's grant:

1. Trip `/cosmos.authz.v1beta1.MsgExec`.
2. Reset the grantee's trips. `*` blocks the granter's `MsgRevoke`.
3. Revoke the grant.
4. Reset `/cosmos.authz.v1beta1.MsgExec`.

### Enforcement

`Keeper.IsAllowed(ctx, typeURL)` implements `baseapp.CircuitBreaker`:

1. A protected type URL is allowed.
2. The type URL is blocked if the disabled list contains it exactly.
3. A type URL in the wrapper set is allowed.
4. The type URL is blocked if the disabled list contains `*` or any
   segment-boundary prefix of it. For `/cosmos.bank.v1beta1.MsgSend` the
   prefixes are `/cosmos.*`, `/cosmos.bank.*` and `/cosmos.bank.v1beta1.*`.
5. Otherwise it is allowed.

A blocked msg fails with `ErrMsgDisabled`, code 10 in the `safety` codespace,
naming the disabled entry that blocks it. The keeper logs
`msg refused by disabled pattern` at debug level with `type_url` and
`pattern`. Per check it runs at most two point lookups plus one per package
segment, and none for a protected type URL.

The check runs in three places.

**Router.** The `MsgServiceRouter` checks every msg it routes, in every exec
mode: tx msgs, msgs that authz `MsgExec`, gov and group proposals dispatch,
and msgs run with `msgservice.Dispatch`. The router reads the breaker on each
call, so `SetCircuitBreaker` can run before or after `RegisterServices`.

**Proposal submission.** Gov and group check a proposal's msgs, recursively,
when it is submitted, through `MsgServiceRouter.CheckMsgsAllowed`, and refuse
the proposal when any of them is disabled. The check runs in every exec mode,
so a proposer that puts the submission in a block without `CheckTx` still
cannot store the proposal. A proposal stored before a trip fails when it
executes while the trip stands.

**Before the ante handler.** BaseApp runs the breaker passed to
`SetCircuitBreaker` over each tx before the ante handler, so a refused tx pays
no fee, keeps its sequence and never enters the mempool. The check:

* covers every top-level msg and, recursively, every msg returned by
  `GetMessages() ([]sdk.Msg, error)` (authz `MsgExec`) or
  `GetMsgs() ([]sdk.Msg, error)` (gov v1 and group `MsgSubmitProposal`),
  including inside protected and wrapper msgs. It descends as deep as the tx
  decoder unpacks `Any` values, `codectypes.MaxUnpackAnyRecursionDepth`, so it
  adds no nesting limit of its own.
* runs in `CheckTx`, `ReCheckTx`, simulation and `PrepareProposal`, and is
  skipped in `ProcessProposal` and `FinalizeBlock`. A tx refused before the
  ante handler in `FinalizeBlock` would keep its sequence, so its signed bytes
  would run after the reset; there the router refuses the msg after the fee
  is paid and the sequence used. Validators accept a block that contains a
  tripped tx, so a proposer that skips the check cannot stop blocks from
  committing.
* reaches `PrepareProposal` only with an app-side mempool, where the SDK
  default `PrepareProposal` leaves tripped txs out. With the default
  `NoOpMempool` the handler does not run the txs. An app that replaces the
  `PrepareProposal` verifier, as cosmos/evm does with
  `NoCheckProposalTxVerifier`, proposes tripped txs, and they fail at the
  router in `FinalizeBlock`.
* covers every ante chain that BaseApp runs through `runTx`, such as a
  separate chain for Ethereum txs. An app with its own `CheckTx` or
  `InsertTx` handler, or a mempool that calls the ante handler directly, such
  as the cosmos/evm mempool, admits a tripped tx to the mempool; see
  [IBC, EVM and wasm](#ibc-evm-and-wasm).
* checks against the disabled list as it stands before the tx, so a tx that
  resets a pattern and then sends a msg the pattern blocked fails `CheckTx`.
  Send that msg in a later tx.

What happens to a tx that contains a tripped msg:

| Where | Result | Fee | Sequence |
| --- | --- | --- | --- |
| `CheckTx` | refused, never enters the mempool | not paid | kept |
| mempool at trip time | evicted by `ReCheckTx` (on by default in CometBFT), or left out by an app-side mempool's `PrepareProposal` | not paid | kept |
| cosmos/evm app-side mempool (JSON-RPC, `InsertTx` or its `CheckTx` handler) | admitted, proposed, and fails at the router in `FinalizeBlock` | paid | used |
| `FinalizeBlock`, such as a tx later in the trip's block or on a node with recheck off | fails at the router | paid | used |

A tx that keeps its sequence executes if anyone broadcasts its signed bytes
after the reset. To cancel it, sign another tx at the same sequence. An
unordered tx, signed with `--unordered --timeout-duration`, has no sequence
and expires at its timeout.

A gov or group proposal that contains a tripped msg fails `CheckTx`, and
one that reaches `FinalizeBlock` is refused at submission. A proposal stored
before the trip fails at execution while the trip stands.

### Gas

The check charges no gas. The keeper runs its lookups on an infinite gas
meter, so a msg uses the same gas with x/safety wired as with no circuit
breaker set, in `FinalizeBlock` and in simulation. The same goes for
`msgservice.Dispatch` and EVM precompiles that call it.

### Direct callers

The router checks only the msgs it routes. A direct call to a msg server
method, such as `bankkeeper.NewMsgServerImpl(k).Send(ctx, msg)`, skips the
check. Code outside the module that owns a msg, such as an EVM precompile or
another module's keeper, runs the msg with `msgservice.Dispatch`:

```go
resp, err := msgservice.Dispatch[*banktypes.MsgSendResponse](ctx, app.MsgServiceRouter(), msg)
```

`Dispatch` runs the router handler on a branch of `ctx`: `ValidateBasic`, the
circuit breaker check and the msg server. It writes the branch and emits the
msg server's events only on success, and returns the typed response.

* The multistore's `CacheMultiStore` must return a branch. The cosmos/evm
  snapshot multistore returns itself; fix it before a precompile switches to
  `Dispatch`, or a reverted EVM call keeps the msg's writes.
* It emits no `message` event (`action`, `sender`, `module`) and no
  `msg_index` attribute.
* It does not check signers; the caller authorizes them.
* The msg must be the gogoproto type, not the pulsar type from
  `cosmossdk.io/api`. A msg with no handler fails with `ErrUnknownRequest`,
  and a nil router returns an error.

Keeper methods, such as a bank keeper send or authz `SaveGrant`, skip the
check. Authz `DispatchActions` runs each msg through the router, so a trip
still blocks the msg it runs. A trip does not stop an upgrade handler that
calls keepers directly. A handler that runs a msg with `msgservice.Dispatch`
is checked like any other routed msg. The circuit migration below dispatches
`MsgTrip`, a protected msg that no trip blocks.

## State

| Collection | Prefix | Key | Value |
| --- | --- | --- | --- |
| `Params` | `0x00` | | `Params{authority, operator, scope}` |
| `DisabledList` | `0x01` | pattern `string` | |

## Messages

```protobuf reference
https://github.com/cosmos/cosmos-sdk/blob/main/proto/cosmos/safety/v1/tx.proto
```

Every msg runs stateless checks first: addresses decode with the chain address
codec, pattern lists are non-empty, patterns are well-formed and unique. The
pattern checks also run in `ValidateBasic`, so CheckTx refuses a malformed
pattern, and gov and group refuse a proposal holding one at submission. Trip
and reset are all-or-nothing.

### MsgUpdateParams

Replaces the params. The signer must pass `sdk.ValidateAuthority`. The new
params need a valid authority, an empty or valid operator, and well-formed,
unique scope patterns. Both addresses must be in the canonical form the
address codec encodes. The msg never changes the disabled list: narrowing the
scope leaves existing entries in place, and the authority resets them.

### MsgTrip

Adds patterns to the disabled list. The signer must equal the non-empty
`params.operator`, in canonical form. Each pattern must:

* be covered by a scope entry,
* block at least one registered msg type URL that is not protected,
* not already be in the disabled list.

A wrapper counts only for its exact URL: `/cosmos.authz.*` is a valid trip
because it blocks `MsgGrant`, and it leaves `MsgExec` running.

A pattern under or beside a broader entry is accepted. With `*` disabled, the
operator trips `/cosmos.bank.v1beta1.MsgSend`, then resets `*`, and `MsgSend`
stays blocked. A broad pattern can also be tripped over narrower entries;
resetting it later leaves them in place.

### MsgReset

Removes patterns from the disabled list. A signer that passes the authority
check may reset any pattern. Otherwise the signer must be the non-empty
operator and each pattern must be covered by its scope. Each pattern must be
in the list exactly as given: resetting `/cosmos.bank.*` does not remove
`/cosmos.bank.v1beta1.MsgSend`.

## Events

| Event | Fields | Emitted by |
| --- | --- | --- |
| `cosmos.safety.v1.EventTrip` | `operator`, `patterns` | `MsgTrip` |
| `cosmos.safety.v1.EventReset` | `sender`, `patterns` | `MsgReset` |
| `cosmos.safety.v1.EventParamsUpdated` | `authority`, `params` | `MsgUpdateParams` |

## Queries

| gRPC | REST | Returns |
| --- | --- | --- |
| `Params` | `GET /cosmos/safety/v1/params` | the params |
| `DisabledList` | `GET /cosmos/safety/v1/disabled_list` | a page of disabled patterns |
| `IsAllowed` | `GET /cosmos/safety/v1/is_allowed?msg_type_url=...` | whether the type URL may execute and, if not, the blocking entry in `blocked_by` |
| `MatchingMsgs` | `GET /cosmos/safety/v1/matching_msgs?pattern=...` | the registered msg type URLs a trip of the pattern would block, sorted and unpaginated |

`IsAllowed` returns `InvalidArgument` for anything but the exact type URL of a
msg the app registers.

`MatchingMsgs` is the dry run for a trip. It applies the protected and wrapper
rules and ignores the operator scope and the disabled list.

## Genesis

```protobuf
message GenesisState {
  Params params = 1;
  repeated string disabled_patterns = 2;
}
```

The default genesis sets the authority passed to `NewKeeper`, no operator, an
empty scope and an empty disabled list. `InitGenesis` fails on invalid params
or a malformed or duplicate pattern. `ExportGenesis` output always imports.
`IsAllowed` ignores a protected type URL listed in genesis.

## Wiring

x/safety supports manual wiring only: no depinject module config, no autocli
options, and gogoproto types only, with no pulsar types in `cosmossdk.io/api`.

```go
app.SafetyKeeper = safetykeeper.NewKeeper(
	appCodec,
	runtime.NewKVStoreService(keys[safetytypes.StoreKey]),
	app.AccountKeeper.AddressCodec(),
	interfaceRegistry,
	authtypes.NewModuleAddress(govtypes.ModuleName).String(),
)
app.SetCircuitBreaker(app.SafetyKeeper)
```

Register `safety.NewAppModule(app.SafetyKeeper)` with the module manager, add
the store key, and add `safetytypes.ModuleName` to the init and export genesis
orders.

### Apps built with depinject

x/safety has no app config module. A `runtime.App` adds it after
`appBuilder.Build` and before `app.Load`:

```go
key := storetypes.NewKVStoreKey(safetytypes.StoreKey)
if err := app.RegisterStores(key); err != nil {
	return err
}
app.SafetyKeeper = safetykeeper.NewKeeper(appCodec, runtime.NewKVStoreService(key),
	app.AccountKeeper.AddressCodec(), interfaceRegistry, authority)
app.SetCircuitBreaker(app.SafetyKeeper)
if err := app.RegisterModules(safety.NewAppModule(app.SafetyKeeper)); err != nil {
	return err
}
app.ModuleManager.SetOrderInitGenesis(initGenesisOrder...) // genutil, then safety
app.ModuleManager.SetOrderExportGenesis(initGenesisOrder...)
app.SetInitChainer(app.InitChainer)
```

The default `x/auth/tx` ante handler needs no change, since BaseApp runs the
check before any ante handler.

`Load` replaces the genesis orders with the app config's when the config sets
them, so leave `init_genesis` and `export_genesis` out of the runtime config
and set them here. `newGroupFixture` in `tests/integration/safety` wires a
depinject app this way.

### Genesis order

Order `safety` after `genutil` in `InitGenesis`. Genutil delivers gentxs
through the router during `InitChain`. With `safety` first, a genesis entry
that covers `/cosmos.staking.v1beta1.MsgCreateValidator` blocks every gentx and
`InitChain` panics.

### Upgrade handler

A chain that adds the module in an upgrade adds `safetytypes.StoreKey` to
`StoreUpgrades.Added`; `RunMigrations` then runs the default genesis. To name
an operator in the same upgrade, set the params right after `RunMigrations`:

```go
app.UpgradeKeeper.SetUpgradeHandler(UpgradeName,
	func(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		vm, err := app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
		if err != nil {
			return nil, err
		}
		return vm, app.SafetyKeeper.SetParams(ctx, safetytypes.Params{
			Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
			Operator:  "cosmos1...", // the operator account
			Scope:     []string{safetytypes.Wildcard},
		})
	},
)
```

`SetParams` validates the params first. The operator can trip from the
upgrade block on.

#### From contrib/x/circuit

In the same upgrade, remove the circuit module, its store key and its keeper,
and pass the safety keeper to `SetCircuitBreaker`.

* The circuit store leaves the app hash once the binary stops mounting it.
  `StoreUpgrades.Deleted` deletes nothing from a store key the app does not
  mount, so the old circuit data stays in the database.
* `RunMigrations` skips circuit's entry in the module version map, and the
  upgrade keeper keeps it.
* x/safety does not read the circuit disabled list or permissions. To keep
  a circuit trip in force through the upgrade block, have the new operator
  trip it in the handler right after `SetParams`. The handler hard-codes the
  type URLs, since the new binary cannot read the circuit store:

```go
app.UpgradeKeeper.SetUpgradeHandler(UpgradeName,
	func(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		vm, err := app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
		if err != nil {
			return nil, err
		}
		operator := "cosmos1..." // the operator account
		if err := app.SafetyKeeper.SetParams(ctx, safetytypes.Params{
			Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
			Operator:  operator,
			Scope:     []string{safetytypes.Wildcard},
		}); err != nil {
			return nil, err
		}
		// circuit's disabled list, read from the chain before the upgrade
		_, err = msgservice.Dispatch[*safetytypes.MsgTripResponse](sdk.UnwrapSDKContext(ctx), app.MsgServiceRouter(),
			safetytypes.NewMsgTrip(operator, "/cosmos.bank.v1beta1.MsgSend"))
		return vm, err
	},
)
```

* A refused trip makes the upgrade handler return an error, and every node
  panics in the upgrade block until validators run a binary with a fixed
  handler. Check circuit's list against
  the new binary and leave out every URL `MsgTrip` refuses:
  * a URL that matches no registered msg, such as a typo or a
    `/cosmos.circuit.*` URL, which the new binary no longer registers (code
    7);
  * a protected URL, such as a gov or upgrade msg, which x/safety never
    blocks (code 7);
  * a URL outside the operator's scope (code 6).
* A node restarted on the new binary checks txs against an empty disabled
  list until the upgrade block runs the handler. A tx it admits to the mempool
  in that window and that the handler then trips fails at the router and pays
  its fee.

`TestUpgradeFromCircuit` in `tests/integration/safety` runs this upgrade,
including x/safety's `InitGenesis` from `RunMigrations` and each refused trip.

## Operating

### Incident runbook

1. Preview the trip: `q safety matching-msgs --pattern <pattern>`.
2. Trip with the operator key.
3. Confirm: `q safety disabled-list`, and `q safety is-allowed` for the
   exploit's msg, which names the blocking entry in `blocked_by`.
4. Patch first. A software upgrade goes through under any trip, since gov and
   upgrade msgs are protected. A fix that is an ordinary msg, such as a
   module's `MsgUpdateParams`, fails `CheckTx` in a gov proposal while a trip
   covers it, because BaseApp checks the msgs nested in `MsgSubmitProposal`,
   and gov refuses the proposal at submission if a proposer includes the tx
   without `CheckTx`. Narrow the trip first: trip the exploit's exact URLs,
   then reset the broad entry.
5. Reset once the fix is live. Txs refused in `CheckTx` keep their sequence
   and execute if rebroadcast after the reset.

| Exploit path | Trip | Stays open | Watch |
| --- | --- | --- | --- |
| one msg type | its exact URL | everything else | keeper callers of the same logic below |
| one module | its prefix, such as `/cosmos.bank.*` | other modules, the module's wrappers | contracts and precompiles that call the module's keeper |
| ICS20 | `/ibc.applications.transfer.v1.MsgTransfer` and `/ibc.core.channel.v1.MsgRecvPacket`, exact; on a chain that wires IBC v2, also `/ibc.core.channel.v2.MsgRecvPacket` and `/ibc.core.channel.v2.MsgSendPacket` | acks, timeouts, client updates, so in-flight packets settle | packet-forward-middleware retries a timed-out forward through the transfer keeper; a v2 trip stops every v2 app, 27-gmp included |
| IBC core or light client | `/ibc.*` or `/ibc.core.client.v1.*` | non-IBC msgs | client trusting periods: reset before the first client expires |
| EVM tx, precompile, precompile keeper call or native transfer | `/cosmos.evm.vm.v1.MsgEthereumTx`, exact | Cosmos txs | with the cosmos/evm mempool, an EVM tx sent after the trip enters the mempool and pays its fee when it fails in `FinalizeBlock` |
| wasm `BankMsg::Burn` or `IbcMsg::SendPacket` | `/cosmwasm.wasm.*`, since instantiate and migrate run contract code too | non-wasm msgs | IBC packet receive, ack and timeout, and sudo callers such as ibc-hooks and IBC callbacks, still run contracts; for a contract with an IBC port, also trip the channel delivery msgs, v1 and v2 |
| wasm contract sending a routed SDK msg | that SDK msg | the contract's other msgs | `ReplyOn::Error` contracts continue after the failure |
| compromised authz grantee | `/cosmos.authz.v1beta1.MsgExec`, exact | direct txs | see [Wrapper set](#wrapper-set) |
| unknown | `*` | protected set and wrappers | grantees under `*`; IBC client trusting periods |

Any trip that covers `MsgUpdateClient` (`/ibc.core.client.v1.*`, `/ibc.*` or
`*`) has a deadline: the shortest trusting period of the chain's clients. A
client that expires during the trip needs gov `MsgRecoverClient`, and a
proposal that contains it cannot be submitted until the reset.

### Gov resets

`MsgReset` fails if any pattern it names is not in the disabled list, and gov
runs a proposal's msgs together, so one failed msg fails them all. If the
operator resets a named entry during the voting period, the gov reset fails,
along with anything in the same proposal. A pattern the operator trips during
the vote stays disabled after the gov reset passes. Agree on the list
with the operator before submitting, ask the operator to make no changes
until the vote ends, and send `MsgUpdateParams` in a proposal of its own.

### Compromised operator

Only the authority removes the operator, with `MsgUpdateParams`, which takes a
gov vote when gov is the authority. Until it executes, the operator can trip
anything in its scope, re-trip after each reset, and reset a named entry to fail
a gov reset.

1. Submit `MsgUpdateParams` that clears or replaces the operator, alone, as
   an expedited proposal.
2. Ask validators and large holders to vote with a directly signed `MsgVote`.
   The operator can block votes cast through authz `MsgExec`, a group policy or
   an interchain account with an exact trip of that path.
3. After it executes, reset the old operator's trips.

A scope of `*` lets one key stop every unprotected msg, IBC client updates
included, until that vote ends. Grant the narrowest scope the operator needs.

The operator can also fail any gov proposal whose msgs its scope covers: it
trips one of them in the block where voting ends and resets it afterward. Gov
runs a passed proposal once, so the proposal stays failed and has to be
submitted again, while the disabled list shows nothing. Alert on trip events
and on proposals that fail with the safety error, not only on the current
disabled list.

### Before an incident

* Appoint the operator and grant its scope right after the upgrade that adds
  the module, with keeper `SetParams` in the upgrade handler or
  `MsgUpdateParams` in a gov proposal.
* Confirm the node binary has the `tx safety` and `q safety` commands, or keep
  the tx JSON from [Without the generic commands](#without-the-generic-commands)
  ready.
* Write down the trusting period of every IBC client on the chain.

### Commands

x/safety defines no CLI code. `simd`, and any app whose root command builds
autocli from `runtimeservices.ExtractAutoCLIOptions`, derives generic commands
from the module's Msg and Query services. `--from` fills the signer field.

```shell
simd tx safety trip --patterns '/cosmos.bank.v1beta1.MsgSend,/cosmos.staking.*' \
  --from operator --chain-id <chain-id> --node <rpc> --fees 2000stake
simd tx safety reset --patterns /cosmos.bank.v1beta1.MsgSend --patterns '/cosmos.staking.*' \
  --from operator --chain-id <chain-id> --node <rpc> --fees 2000stake
simd tx safety update-params \
  --params '{"authority":"cosmos1...","operator":"cosmos1...","scope":["/cosmos.bank.*"]}' \
  --from authority --chain-id <chain-id> --node <rpc> --fees 2000stake
```

`--patterns` takes a comma-separated list, repeats, or both. Quote `*` and
prefix patterns. The authority resets with the same `reset` command. A gov
authority sends `MsgUpdateParams` or `MsgReset` in a proposal file for
`simd tx gov submit-proposal`.

```shell
simd q safety params --node <rpc>
simd q safety disabled-list --node <rpc>
simd q safety is-allowed --msg-type-url /cosmos.bank.v1beta1.MsgSend --node <rpc>
simd q safety matching-msgs --pattern '/cosmos.bank.*' --node <rpc>
```

For a blocked msg, `is-allowed` prints `blocked_by` and omits `allowed`, since
the output skips default values.

#### Without the generic commands

The binary still registers the msg types, so the operator signs tx JSON and
queries the REST gateway. Save as `trip.json`:

```json
{
  "body": {
    "messages": [
      {
        "@type": "/cosmos.safety.v1.MsgTrip",
        "operator": "cosmos1...",
        "patterns": ["/cosmos.bank.v1beta1.MsgSend", "/cosmos.staking.*"]
      }
    ]
  },
  "auth_info": {
    "fee": {"amount": [{"denom": "stake", "amount": "2000"}], "gas_limit": "200000"}
  },
  "signatures": []
}
```

```shell
simd tx sign trip.json --from operator --chain-id <chain-id> --node <rpc> > trip.signed.json
simd tx broadcast trip.signed.json --node <rpc>
curl '<api>/cosmos/safety/v1/is_allowed?msg_type_url=/cosmos.bank.v1beta1.MsgSend'
```

A reset uses `"@type": "/cosmos.safety.v1.MsgReset"` and `"sender"` in place
of `"operator"`.

## IBC, EVM and wasm

No test in this repo runs ibc-go, cosmos/evm or wasmd. ADR 077 lists the tests
in those repos behind this section.

### IBC relaying

Relayers deliver packets, acks, timeouts and client updates as ordinary msgs,
and the router checks each one.

| Exact trip | Effect |
| --- | --- |
| `/ibc.core.channel.v1.MsgRecvPacket` | Inbound packets wait. One that times out refunds on its source chain; one delivered after the reset and before its timeout executes. |
| `/ibc.core.channel.v1.MsgAcknowledgement` | Acks fail, so the chain refunds an error-acked packet only after the reset. |
| `/ibc.core.client.v1.MsgUpdateClient` | No light client on the chain updates, so recv and ack fail proof verification. Misbehavior submissions fail too, since ibc-go v11 takes misbehavior in `MsgUpdateClient`. |

`/ibc.core.channel.v1.*` does not cover
`/ibc.applications.transfer.v1.MsgTransfer`, so the chain keeps escrowing
sends it can neither ack nor time out until the reset. Add the `MsgTransfer`
URL or trip `/ibc.*`.

IBC v2 delivers packets with its own msgs:

| Exact trip | Effect |
| --- | --- |
| `/ibc.core.channel.v2.MsgRecvPacket` | Inbound v2 packets wait, as with v1. |
| `/ibc.core.channel.v2.MsgAcknowledgement` | v2 acks fail until the reset. |
| `/ibc.core.channel.v2.MsgSendPacket` | Outbound v2 packets that a user sends directly, including ICS20 payloads, fail. A `MsgTransfer` trip does not cover them. |

A trip of the v1 channel msgs does not stop v2 packets. On a chain that wires
IBC v2, trip both versions, or `/ibc.core.channel.*`.

x/safety does not protect `MsgRecoverClient`, so while a trip covers it gov
refuses a proposal that wraps it at submission, and a proposal stored before
the trip fails at execution.

Under `*` every IBC msg fails. After the reset, packets inside their timeout
relay and ack, and packets past it refund on their source.

### ICS20 transfers

The router refuses a routed `MsgTransfer` under a trip. Released
packet-forward-middleware calls the transfer keeper's `Transfer` method
directly, so a forward still escrows and sends. Once it forwards the
`MsgTransfer` with `msgservice.Dispatch`, a trip refuses the forward: the
middle chain writes an error ack and the previous hop refunds the sender. The cosmos/evm ICS20 precompile reverts with nothing
escrowed once it runs the msg with `msgservice.Dispatch`.

### Interchain account hosts

The ICA host routes packet msgs through the router. For a tripped msg the host
returns an error ack, `ABCI code: 10: error handling packet: see events for
details`, and moves no funds; the x/safety reason appears only in the host
chain's events. `CheckTx` cannot see msgs inside packet data, so the
`MsgRecvPacket` succeeds and pays its fee. Protected msgs run: under
`/cosmos.*` a gov `MsgVote` sent through an interchain account executes.

### EVM chains

cosmos/evm sends every EVM tx as `/cosmos.evm.vm.v1.MsgEthereumTx`. Under an
exact trip of it, or `*`, the router refuses every EVM tx, precompile calls
included.

* BaseApp checks a tx before the ante handler only when the tx reaches
  `runTx`. The cosmos/evm mempool admits EVM txs from JSON-RPC, `InsertTx`
  and its `CheckTx` handler, and runs the ante handler without `runTx`; a
  tripped EVM tx therefore enters the mempool. The cosmos/evm
  `PrepareProposal` verifier skips `runTx`, and the proposer includes the tx.
  `ProcessProposal` skips the check, so validators accept the block, and the
  tx fails at the router in `FinalizeBlock` with code 10, pays its fee and
  uses its nonce.
* `eth_call` and `eth_estimateGas` route no `MsgEthereumTx`, so under its trip
  a value transfer estimates at 21000 gas and a gov precompile vote simulates
  as a success. A precompile that runs a tripped msg with `Dispatch` fails in
  both.
* An EVM value transfer moves the native denom without a bank msg, so a
  `/cosmos.bank.v1beta1.MsgSend` trip does not stop it.
* IBC callbacks run contract code with `CallEVMWithData`, not a
  `MsgEthereumTx`, so a trip of `MsgEthereumTx` does not stop a callback. Trip
  the IBC msg that delivers it, such as `MsgRecvPacket` or
  `MsgAcknowledgement`. Precompile calls inside the callback are still
  checked.

### CosmWasm contracts

wasmd routes `BankMsg::Send`, staking, gov, `CosmosMsg::Any`, Stargate and
`IbcMsg::Transfer` msgs through the router, so a tripped SDK msg fails the
contract execution and moves no funds. `CheckTx` admits the outer
`MsgExecuteContract`. Gov msgs stay protected.

`BankMsg::Burn` and `IbcMsg::SendPacket` call keepers directly and skip a
selective trip. The bank module defines no `MsgBurn`, so a trip of
`/cosmos.bank.v1beta1.MsgBurn` fails with code 7.

A contract that sends a tripped msg as a submessage with `ReplyOn::Error`
continues, and sees only `codespace: safety, code: 10` in its reply.

A contract runs on packet receive, ack and timeout without a
`MsgExecuteContract`, so a trip of `MsgExecuteContract` does not stop it. Trip
the IBC msg that delivers the packet. Msgs the contract emits are still
checked.

## Known gaps

### Direct keeper calls

Code that calls a keeper or a msg server directly skips a selective trip.
Known paths:

* cosmos/evm precompile methods that call SDK keepers: distribution
  `claimRewards` and ics02 `updateClient` until they run their msgs with
  `msgservice.Dispatch`, and WERC20 `deposit`, which has no msg to run,
* EVM native value transfers,
* the ibc-go transfer keeper's `Transfer` and `SendTransfer`, which
  packet-forward-middleware calls until it forwards with `msgservice.Dispatch`,
* the ibc-go channel keeper's `SendPacket`,
* wasmd `BankMsg::Burn` and `IbcMsg::SendPacket`,
* group `MsgCreateGroupWithPolicy`, which runs the `MsgCreateGroup`,
  `MsgCreateGroupPolicy`, `MsgUpdateGroupAdmin` and `MsgUpdateGroupPolicyAdmin`
  handlers without the router. To stop group or policy creation, trip
  `MsgCreateGroupWithPolicy` as well, or trip `/cosmos.group.*`.

A `*` trip stops each of these at the tx msg that starts it.

### Legacy gov proposals

A `MsgExecLegacyContent` proposal runs a v1beta1 content handler through the
gov legacy router, not the msg router, and gov msgs are protected, so no trip
stops it. SimApp registers only the text proposal handler. A chain that still
registers a content handler that moves funds or changes state runs it outside
x/safety.

### Exact wrapper trips

An authority that acts only through a wrapper loses that path while the
operator keeps an exact trip of the wrapper:

* an authz grantee, under a trip of `/cosmos.authz.v1beta1.MsgExec`;
* a group policy with no reset proposal pending, under a trip of group
  `MsgSubmitProposal`;
* a group whose decision policy needs votes from non-proposers, under a trip
  of group `MsgVote`.

The path returns when the operator resets the trip. Otherwise recovery needs a
gov proposal that sets the consensus `AuthorityParams` override, or a software
upgrade. When the locked-out authority is the override itself, neither works,
and recovery needs validators to switch to a new binary off chain. Use gov or
a directly signing account as the authority and as the override.

### Grantees under `*`

A `*` trip leaves authz `MsgExec` running, so a grantee can still run the
protected msgs and wrappers it was granted. [Wrapper set](#wrapper-set) lists
the steps to cut it off.

### Interchain accounts

An authority that acts through an interchain account needs `MsgRecvPacket` and
client updates, which `*` and `/ibc.*` block. Use gov, a directly signing
account or a group policy as the authority.

## Changes from x/circuit

| x/circuit | x/safety |
| --- | --- |
| Empty type URL lists succeeded and changed nothing | Empty lists are rejected |
| Any string could be tripped | A pattern must match a registered, unprotected msg |
| `MsgResetCircuitBreaker` could be tripped | Protected set, always allowed |
| Permission levels table and super admin delegation | One operator in params |
| Authority fixed at build time, compared with `bytes.Equal` | Authority in params, checked with `sdk.ValidateAuthority` |
| Revoked permissions left state that failed genesis validation | Genesis export always imports |
| Untyped events with comma-joined attributes | Typed proto events |
| Unregistered errors | Registered errors |
| Unpaginated disabled list query | Paginated |
| Ante decorator checked top-level msgs; the router refused nested msgs only at execution, after the fee was charged | BaseApp checks top-level and nested msgs before the ante handler in every exec mode except `FinalizeBlock`, where the router refuses them |
| Exact type URLs only | Exact, prefix and `*` patterns |
