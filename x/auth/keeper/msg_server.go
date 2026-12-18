package keeper

import (
	"context"

	errorsmod "cosmossdk.io/errors"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

var _ types.MsgServer = msgServer{}

type msgServer struct {
	ak AccountKeeper
}

// NewMsgServerImpl returns an implementation of the x/auth MsgServer interface.
func NewMsgServerImpl(ak AccountKeeper) types.MsgServer {
	return &msgServer{
		ak: ak,
	}
}

func (ms msgServer) UpdateParams(goCtx context.Context, msg *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)

	if err := sdk.ValidateAuthority(ctx, ms.ak.authority, msg.Authority); err != nil {
		return nil, err
	}

	if err := msg.Params.Validate(); err != nil {
		return nil, err
	}
	if err := ms.ak.Params.Set(ctx, msg.Params); err != nil {
		return nil, err
	}

	return &types.MsgUpdateParamsResponse{}, nil
}

// RotatePubKey replaces the pubkey of msg's account, keeping its address,
// concrete type, account number and sequence.
func (ms msgServer) RotatePubKey(goCtx context.Context, msg *types.MsgRotatePubKey) (*types.MsgRotatePubKeyResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)

	signModeHandler, sigGasConsumer, err := types.UseRotateAuthorization(ctx, msg)
	if err != nil {
		return nil, err
	}

	params := ms.ak.GetParams(ctx)
	if !params.PubKeyRotationEnabled {
		return nil, types.ErrPubKeyRotateDisabled
	}

	addr, err := ms.ak.addressCodec.StringToBytes(msg.Address)
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidAddress, "invalid address: %s", err)
	}
	acc := ms.ak.GetAccount(ctx, addr)
	if acc == nil {
		return nil, errorsmod.Wrapf(types.ErrAccountNotRekeyable, "account %s does not exist", msg.Address)
	}
	// A signer's pubkey is stored by the ante handler, so a nil key means the
	// account never had one, like a contract or interchain account.
	oldPk := acc.GetPubKey()
	_, isModuleAcc := acc.(sdk.ModuleAccountI)
	_, isModuleCred := oldPk.(*types.ModuleCredential)
	if oldPk == nil || isModuleAcc || isModuleCred {
		return nil, errorsmod.Wrapf(types.ErrAccountNotRekeyable, "%s is a module account or has no user pubkey", msg.Address)
	}

	var newPk cryptotypes.PubKey
	if msg.NewPubKey != nil {
		newPk, _ = msg.NewPubKey.GetCachedValue().(cryptotypes.PubKey)
	}
	if err := types.ValidateRotatePubKey(oldPk, newPk, params); err != nil {
		return nil, err
	}
	if ms.ak.rekeyPubKeyCheck != nil {
		if err := ms.ak.rekeyPubKeyCheck(newPk); err != nil {
			return nil, errorsmod.Wrap(types.ErrInvalidNewPubKey, err.Error())
		}
	}

	ctx.GasMeter().ConsumeGas(params.PubKeyRotationCost, "rotate pubkey")

	// The ante handler has incremented the sequence the tx was signed with,
	// which the proof must be bound to.
	if err := types.VerifyRotatePubKeyProof(
		ctx, signModeHandler, sigGasConsumer, params,
		acc.GetAccountNumber(), msg.Address, newPk, acc.GetSequence()-1, msg.Proof,
	); err != nil {
		return nil, err
	}
	if hooks := *ms.ak.rotateHooks; hooks != nil {
		if err := hooks.BeforePubKeyRotate(ctx, addr, oldPk, newPk); err != nil {
			return nil, err
		}
	}

	if err := acc.SetPubKey(newPk); err != nil {
		return nil, err
	}
	ms.ak.SetAccount(ctx, acc)

	oldPkAny, err := codectypes.NewAnyWithValue(oldPk)
	if err != nil {
		return nil, err
	}
	oldPkAddr, err := ms.ak.addressCodec.BytesToString(oldPk.Address())
	if err != nil {
		return nil, err
	}
	newPkAddr, err := ms.ak.addressCodec.BytesToString(newPk.Address())
	if err != nil {
		return nil, err
	}
	if err := ctx.EventManager().EmitTypedEvent(&types.EventRotatePubKey{
		Address:          msg.Address,
		OldPubKey:        oldPkAny,
		OldPubKeyAddress: oldPkAddr,
		NewPubKey:        msg.NewPubKey,
		NewPubKeyAddress: newPkAddr,
	}); err != nil {
		return nil, err
	}

	return &types.MsgRotatePubKeyResponse{}, nil
}
