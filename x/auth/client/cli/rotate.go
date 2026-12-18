package cli

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	signingv1beta1 "cosmossdk.io/api/cosmos/tx/signing/v1beta1"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/version"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

const flagProof = "proof"

// rotateTxTimeout bounds how long rotate-pubkey waits for its tx to commit.
var rotateTxTimeout = time.Minute

// NewTxCmd returns the custom tx commands of the auth module.
func NewTxCmd() *cobra.Command {
	txCmd := &cobra.Command{
		Use:                        types.ModuleName,
		Short:                      "Auth transaction subcommands",
		DisableFlagParsing:         true,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	txCmd.AddCommand(NewSignRotateProofCmd(), NewRotatePubKeyCmd())

	return txCmd
}

// NewSignRotateProofCmd returns a command that signs the proof of possession
// a MsgRotatePubKey needs from its new pubkey.
func NewSignRotateProofCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sign-rotate-proof [account-address] [new-pubkey-json]",
		Short: "Sign a proof that a new pubkey agrees to control an account",
		Long: `Sign the proof of possession that rotate-pubkey needs from the new pubkey of
[account-address]. The --from key must be the new pubkey or, for a multisig new
pubkey, one of its members; each member signs separately.

The proof binds the chain ID and the account's number, address and sequence, so it
is valid only until the account sends its next ordered tx. The account number and
sequence are queried unless given; in offline mode --account-number and --sequence
are required.`,
		Example: fmt.Sprintf(`%s tx auth sign-rotate-proof cosmos1... "$(%s keys show new-key -p)" --from new-key > proof.json`, version.AppName, version.AppName),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			addr, newPk, err := parseRotateArgs(clientCtx, args)
			if err != nil {
				return err
			}
			if clientCtx.FromName == "" {
				return errors.New("a --from key is required to sign the proof")
			}
			rec, err := clientCtx.Keyring.Key(clientCtx.FromName)
			if err != nil {
				return err
			}
			signerPk, err := rec.GetPubKey()
			if err != nil {
				return err
			}
			if !containsKey(newPk, signerPk) {
				return fmt.Errorf("key %s is neither the new pubkey nor one of its members", clientCtx.FromName)
			}

			txf, err := tx.NewFactoryCLI(clientCtx, cmd.Flags())
			if err != nil {
				return err
			}
			// NewFactoryCLI requires both flags in offline mode; online, unset
			// ones are queried.
			accNum, _ := cmd.Flags().GetUint64(flags.FlagAccountNumber)
			seq, _ := cmd.Flags().GetUint64(flags.FlagSequence)
			if !clientCtx.Offline {
				num, s, err := clientCtx.AccountRetriever.GetAccountNumberSequence(clientCtx, addr)
				if err != nil {
					return err
				}
				if !cmd.Flags().Changed(flags.FlagAccountNumber) {
					accNum = num
				}
				if !cmd.Flags().Changed(flags.FlagSequence) {
					seq = s
				}
			}

			signMode := txf.SignMode()
			if signMode == signing.SignMode_SIGN_MODE_UNSPECIFIED {
				signMode = signing.SignMode(clientCtx.TxConfig.SignModeHandler().DefaultMode())
			}
			txData, signerData, err := types.RotatePubKeyProofTxData(clientCtx.ChainID, accNum, addr.String(), newPk, seq)
			if err != nil {
				return err
			}
			signBytes, err := clientCtx.TxConfig.SignModeHandler().GetSignBytes(
				clientCtx.GetCmdContextWithFallback(), signingv1beta1.SignMode(signMode), signerData, txData,
			)
			if err != nil {
				return err
			}
			sig, pub, err := clientCtx.Keyring.Sign(clientCtx.FromName, signBytes, signMode)
			if err != nil {
				return err
			}
			bz, err := clientCtx.TxConfig.MarshalSignatureJSON([]signing.SignatureV2{{
				PubKey:   pub,
				Data:     &signing.SingleSignatureData{SignMode: signMode, Signature: sig},
				Sequence: seq,
			}})
			if err != nil {
				return err
			}

			closeFunc, err := setOutputFile(cmd)
			if err != nil {
				return err
			}
			defer closeFunc()
			cmd.Printf("%s\n", bz)
			return nil
		},
	}

	cmd.Flags().String(flags.FlagOutputDocument, "", "The document is written to the given file instead of STDOUT")
	flags.AddTxFlagsToCmd(cmd)

	return cmd
}

// NewRotatePubKeyCmd returns a command that sends a MsgRotatePubKey and
// updates the keyring's recorded accounts once it commits.
func NewRotatePubKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rotate-pubkey [account-address] [new-pubkey-json]",
		Short: "Replace an account's pubkey while keeping its address",
		Long: `Replace the pubkey of [account-address] with [new-pubkey-json]. The tx is signed
by the account's current key (--from). --proof takes the files written by
sign-rotate-proof, comma separated; for a multisig new pubkey they are combined into
one multisignature.

The tx is broadcast in sync mode and the command waits for it to commit. On success
the keyring records the account on the new key's record for this chain, if the new
key is in the keyring, and removes the --from key's record of it.

Make sure you control the new pubkey: afterwards the account, including staked funds
and any validator it operates, is only reachable through it.`,
		Example: fmt.Sprintf(`%s tx auth rotate-pubkey cosmos1... "$(%s keys show new-key -p)" --proof proof.json --from old-key`, version.AppName, version.AppName),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			addr, newPk, err := parseRotateArgs(clientCtx, args)
			if err != nil {
				return err
			}
			if !addr.Equals(clientCtx.GetFromAddress()) {
				return fmt.Errorf("--from signs for %s, not %s; pass --%s or record the account with 'keys set-account'",
					clientCtx.GetFromAddress(), addr, flags.FlagSignerAddress)
			}
			files, _ := cmd.Flags().GetString(flagProof)
			proof, err := combineProofFiles(clientCtx, newPk, files)
			if err != nil {
				return err
			}
			pkAny, err := codectypes.NewAnyWithValue(newPk)
			if err != nil {
				return err
			}
			msg := &types.MsgRotatePubKey{Address: addr.String(), NewPubKey: pkAny, Proof: proof}

			if clientCtx.GenerateOnly || clientCtx.IsAux {
				return tx.GenerateOrBroadcastTxCLI(clientCtx, cmd.Flags(), msg)
			}
			txf, err := tx.NewFactoryCLI(clientCtx, cmd.Flags())
			if err != nil {
				return err
			}
			res, err := tx.SignAndBroadcastTx(clientCtx.WithBroadcastMode(flags.BroadcastSync), txf, msg)
			if err != nil || res == nil {
				return err
			}
			if res.Code == 0 {
				if res, err = awaitTx(clientCtx, res.TxHash); err != nil {
					return err
				}
			}
			if err := clientCtx.PrintProto(res); err != nil {
				return err
			}
			if res.Code != 0 {
				return fmt.Errorf("rotation failed with code %d: %s", res.Code, res.RawLog)
			}
			return updateRotatedKeys(cmd, clientCtx, addr, newPk)
		},
	}

	cmd.Flags().String(flagProof, "", "Comma-separated proof files written by sign-rotate-proof")
	_ = cmd.MarkFlagRequired(flagProof)
	flags.AddTxFlagsToCmd(cmd)

	return cmd
}

// parseRotateArgs parses the [account-address] and [new-pubkey-json] args.
func parseRotateArgs(clientCtx client.Context, args []string) (sdk.AccAddress, cryptotypes.PubKey, error) {
	addr, err := sdk.AccAddressFromBech32(args[0])
	if err != nil {
		return nil, nil, fmt.Errorf("invalid account address %s: %w", args[0], err)
	}
	var newPk cryptotypes.PubKey
	if err := clientCtx.Codec.UnmarshalInterfaceJSON([]byte(args[1]), &newPk); err != nil {
		return nil, nil, fmt.Errorf("invalid new pubkey: %w", err)
	}
	// Check the key before anything calls Address() on it. The tx sig limit is
	// the chain's to enforce.
	if err := types.ValidateRotatePubKey(nil, newPk, types.Params{TxSigLimit: math.MaxUint64}); err != nil {
		return nil, nil, err
	}
	return addr, newPk, nil
}

// containsKey reports whether target is pk or a member of pk at any depth.
func containsKey(pk, target cryptotypes.PubKey) bool {
	if pk.Equals(target) {
		return true
	}
	if msig, ok := pk.(*kmultisig.LegacyAminoPubKey); ok {
		for _, sub := range msig.GetPubKeys() {
			if containsKey(sub, target) {
				return true
			}
		}
	}
	return false
}

// combineProofFiles reads the signatures in the comma-separated files and
// returns them as newPk's encoded proof.
func combineProofFiles(clientCtx client.Context, newPk cryptotypes.PubKey, files string) ([]byte, error) {
	var sigs []signing.SignatureV2
	for _, f := range strings.Split(files, ",") {
		bz, err := os.ReadFile(strings.TrimSpace(f))
		if err != nil {
			return nil, err
		}
		fileSigs, err := clientCtx.TxConfig.UnmarshalSignatureJSON(bz)
		if err != nil {
			return nil, fmt.Errorf("invalid proof file %s: %w", f, err)
		}
		sigs = append(sigs, fileSigs...)
	}
	for _, sig := range sigs {
		if !containsKey(newPk, sig.PubKey) {
			return nil, errors.New("a proof signature is not by the new pubkey or one of its members")
		}
	}
	data := combineProof(newPk, sigs)
	if data == nil {
		return nil, errors.New("no proof signatures")
	}
	return signing.SignatureDataToProto(data).Marshal()
}

// combineProof returns pk's signature data from sigs: the data of a signature
// by pk itself, else for a multisig the multisignature of its members'
// signatures, or nil if there are none.
func combineProof(pk cryptotypes.PubKey, sigs []signing.SignatureV2) signing.SignatureData {
	for _, sig := range sigs {
		if pk.Equals(sig.PubKey) {
			return sig.Data
		}
	}
	msig, ok := pk.(*kmultisig.LegacyAminoPubKey)
	if !ok {
		return nil
	}
	subKeys := msig.GetPubKeys()
	data := multisig.NewMultisig(len(subKeys))
	for i, sub := range subKeys {
		if d := combineProof(sub, sigs); d != nil {
			multisig.AddSignature(data, d, i)
		}
	}
	if len(data.Signatures) == 0 {
		return nil
	}
	return data
}

// awaitTx polls for the committed result of the tx with the given hash.
func awaitTx(clientCtx client.Context, hash string) (*sdk.TxResponse, error) {
	deadline := time.Now().Add(rotateTxTimeout)
	for {
		res, err := authtx.QueryTx(clientCtx, hash)
		if err == nil {
			return res, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for tx %s to commit: %w", hash, err)
		}
		time.Sleep(time.Second)
	}
}

// updateRotatedKeys updates the keyring after addr rotated to newPk: the
// --from key's entry for addr is removed if addr's on-chain pubkey is no
// longer that key, and an entry for addr is added to newPk's record if addr's
// on-chain pubkey is still newPk and the record has none for the chain.
func updateRotatedKeys(cmd *cobra.Command, clientCtx client.Context, addr sdk.AccAddress, newPk cryptotypes.PubKey) error {
	recorder, ok := clientCtx.Keyring.(keyring.AccountRecorder)
	if !ok {
		cmd.PrintErrf("keyring %T cannot record accounts; use --%s to sign for %s\n", clientCtx.Keyring, flags.FlagSignerAddress, addr)
		return nil
	}
	acc, err := clientCtx.AccountRetriever.GetAccount(clientCtx, addr)
	if err != nil {
		return err
	}
	onChain, chainID := acc.GetPubKey(), clientCtx.ChainID

	old, err := clientCtx.Keyring.Key(clientCtx.FromName)
	if err != nil {
		return err
	}
	oldPk, err := old.GetPubKey()
	if err != nil {
		return err
	}
	if old.Accounts[chainID] == addr.String() && !oldPk.Equals(onChain) {
		if err := recorder.SetAccount(old.Name, chainID, ""); err != nil {
			return err
		}
		cmd.PrintErrf("Key %s no longer signs for %s on chain %s\n", old.Name, addr, chainID)
	}

	if onChain == nil || !onChain.Equals(newPk) {
		return nil
	}
	// Nothing to do if the new key is not in the keyring or has an entry.
	rec, err := clientCtx.Keyring.KeyByAddress(sdk.AccAddress(newPk.Address()))
	if err != nil || rec.Accounts[chainID] != "" {
		return nil
	}
	if err := recorder.SetAccount(rec.Name, chainID, addr.String()); err != nil {
		return err
	}
	cmd.PrintErrf("Key %s now signs for %s on chain %s\n", rec.Name, addr, chainID)
	return nil
}
