package types

import errorsmod "cosmossdk.io/errors"

// x/auth module sentinel errors
var (
	ErrPubKeyRotateDisabled = errorsmod.Register(ModuleName, 2, "pubkey rotation is disabled")
	ErrAccountNotRekeyable  = errorsmod.Register(ModuleName, 3, "account cannot rotate its pubkey")
	ErrInvalidNewPubKey     = errorsmod.Register(ModuleName, 4, "invalid new pubkey")
	ErrInvalidPubKeyProof   = errorsmod.Register(ModuleName, 5, "invalid pubkey proof of possession")
	ErrRotateNotTopLevel    = errorsmod.Register(ModuleName, 6, "pubkey rotation must be the only top-level message of its tx")
)
