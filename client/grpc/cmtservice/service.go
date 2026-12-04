package cmtservice

import (
	"context"

	abci "github.com/cometbft/cometbft/abci/types"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"github.com/grpc-ecosystem/grpc-gateway/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	qtypes "github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/cosmos-sdk/version"
)

var (
	_ ServiceServer                      = queryServer{}
	_ codectypes.UnpackInterfacesMessage = &GetLatestValidatorSetResponse{}
)

type (
	abciQueryFn = func(context.Context, *abci.RequestQuery) (*abci.ResponseQuery, error)

	queryServer struct {
		clientCtx         client.Context
		interfaceRegistry codectypes.InterfaceRegistry
		queryFn           abciQueryFn
	}
)

// NewQueryServer creates a new CometBFT query server.
func NewQueryServer(
	clientCtx client.Context,
	interfaceRegistry codectypes.InterfaceRegistry,
	queryFn abciQueryFn,
) ServiceServer {
	return queryServer{
		clientCtx:         clientCtx,
		interfaceRegistry: interfaceRegistry,
		queryFn:           queryFn,
	}
}

// GetSyncing implements ServiceServer.GetSyncing
func (s queryServer) GetSyncing(ctx context.Context, _ *GetSyncingRequest) (*GetSyncingResponse, error) {
	status, err := GetNodeStatus(ctx, s.clientCtx)
	if err != nil {
		return nil, err
	}

	return &GetSyncingResponse{
		Syncing:             status.SyncInfo.CatchingUp,
		EarliestBlockHeight: status.SyncInfo.EarliestBlockHeight,
		LatestBlockHeight:   status.SyncInfo.LatestBlockHeight,
	}, nil
}

// GetLatestBlock implements ServiceServer.GetLatestBlock
func (s queryServer) GetLatestBlock(ctx context.Context, _ *GetLatestBlockRequest) (*GetLatestBlockResponse, error) {
	status, err := getBlock(ctx, s.clientCtx, nil)
	if err != nil {
		return nil, err
	}

	protoBlockID := status.BlockID.ToProto()
	protoBlock, err := status.Block.ToProto()
	if err != nil {
		return nil, err
	}

	return &GetLatestBlockResponse{
		BlockId:  &protoBlockID,
		Block:    protoBlock,
		SdkBlock: convertBlock(protoBlock),
	}, nil
}

// GetBlockByHeight implements ServiceServer.GetBlockByHeight
func (s queryServer) GetBlockByHeight(ctx context.Context, req *GetBlockByHeightRequest) (*GetBlockByHeightResponse, error) {
	blockHeight, err := getBlockHeight(ctx, s.clientCtx)
	if err != nil {
		return nil, err
	}

	if req.Height > blockHeight {
		return nil, status.Error(codes.InvalidArgument, "requested block height is bigger than the chain length")
	}

	protoBlockID, protoBlock, err := GetProtoBlock(ctx, s.clientCtx, &req.Height)
	if err != nil {
		return nil, err
	}

	return &GetBlockByHeightResponse{
		BlockId:  &protoBlockID,
		Block:    protoBlock,
		SdkBlock: convertBlock(protoBlock),
	}, nil
}

// GetLatestValidatorSet implements ServiceServer.GetLatestValidatorSet
func (s queryServer) GetLatestValidatorSet(ctx context.Context, req *GetLatestValidatorSetRequest) (*GetLatestValidatorSetResponse, error) {
	return validatorsByOffset(ctx, s.clientCtx, nil, req.Pagination)
}

func (m *GetLatestValidatorSetResponse) UnpackInterfaces(unpacker codectypes.AnyUnpacker) error {
	var pubKey cryptotypes.PubKey
	for _, val := range m.Validators {
		err := unpacker.UnpackAny(val.PubKey, &pubKey)
		if err != nil {
			return err
		}
	}

	return nil
}

// GetValidatorSetByHeight implements ServiceServer.GetValidatorSetByHeight
func (s queryServer) GetValidatorSetByHeight(ctx context.Context, req *GetValidatorSetByHeightRequest) (*GetValidatorSetByHeightResponse, error) {
	blockHeight, err := getBlockHeight(ctx, s.clientCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to parse chain height")
	}

	if req.Height > blockHeight {
		return nil, status.Error(codes.InvalidArgument, "requested block height is bigger then the chain length")
	}

	r, err := validatorsByOffset(ctx, s.clientCtx, &req.Height, req.Pagination)
	if err != nil {
		return nil, err
	}

	return &GetValidatorSetByHeightResponse{
		BlockHeight: r.BlockHeight,
		Validators:  r.Validators,
		Pagination:  r.Pagination,
	}, nil
}

func ValidatorsOutput(ctx context.Context, clientCtx client.Context, height *int64, page, limit int) (*GetLatestValidatorSetResponse, error) {
	vs, err := getValidators(ctx, clientCtx, height, page, limit)
	if err != nil {
		return nil, err
	}

	return validatorsResponse(vs.BlockHeight, vs.Total, vs.Validators)
}

// cometMaxPerPage is the largest page size CometBFT's /validators endpoint
// returns. Larger per_page values are silently lowered to it.
const cometMaxPerPage = 100

// validatorsByOffset returns up to limit validators starting at offset, as
// given in pageReq.
//
// CometBFT pages the validator set by page number and caps the page size at
// cometMaxPerPage, so offset and limit can't be turned into a single page
// request: an offset that isn't a multiple of the limit, or a limit above
// cometMaxPerPage, would select the wrong validators. Instead, this fetches
// the CometBFT pages that cover the requested range and slices them.
func validatorsByOffset(ctx context.Context, clientCtx client.Context, height *int64, pageReq *qtypes.PageRequest) (*GetLatestValidatorSetResponse, error) {
	offset := pageReq.GetOffset()
	limit := pageReq.GetLimit()
	if limit == 0 {
		limit = qtypes.DefaultLimit
	}

	page := int(offset/cometMaxPerPage) + 1
	skip := int(offset % cometMaxPerPage)

	var (
		vals  []*cmttypes.Validator
		total int
		res   *coretypes.ResultValidators
	)
	for {
		var err error
		res, err = getValidators(ctx, clientCtx, height, page, cometMaxPerPage)
		if err != nil {
			return nil, err
		}
		// Read the following pages at the same height, so they come from the
		// same validator set when querying the latest one.
		height = &res.BlockHeight
		total = res.Total

		if skip < len(res.Validators) {
			vals = append(vals, res.Validators[skip:]...)
		}
		skip = 0

		if uint64(len(vals)) >= limit || len(res.Validators) == 0 || page*cometMaxPerPage >= total {
			break
		}
		page++
	}

	if uint64(len(vals)) > limit {
		vals = vals[:limit]
	}

	return validatorsResponse(res.BlockHeight, total, vals)
}

func validatorsResponse(blockHeight int64, total int, vals []*cmttypes.Validator) (*GetLatestValidatorSetResponse, error) {
	resp := GetLatestValidatorSetResponse{
		BlockHeight: blockHeight,
		Validators:  make([]*Validator, len(vals)),
		Pagination: &qtypes.PageResponse{
			Total: uint64(total),
		},
	}

	for i, v := range vals {
		pk, err := cryptocodec.FromCmtPubKeyInterface(v.PubKey)
		if err != nil {
			return nil, err
		}
		anyPub, err := codectypes.NewAnyWithValue(pk)
		if err != nil {
			return nil, err
		}

		resp.Validators[i] = &Validator{
			Address:          sdk.ConsAddress(v.Address).String(),
			ProposerPriority: v.ProposerPriority,
			PubKey:           anyPub,
			VotingPower:      v.VotingPower,
		}
	}

	return &resp, nil
}

// GetNodeInfo implements ServiceServer.GetNodeInfo
func (s queryServer) GetNodeInfo(ctx context.Context, _ *GetNodeInfoRequest) (*GetNodeInfoResponse, error) {
	status, err := GetNodeStatus(ctx, s.clientCtx)
	if err != nil {
		return nil, err
	}

	protoNodeInfo := status.NodeInfo.ToProto()
	nodeInfo := version.NewInfo()

	deps := make([]*Module, len(nodeInfo.BuildDeps))

	for i, dep := range nodeInfo.BuildDeps {
		deps[i] = &Module{
			Path:    dep.Path,
			Sum:     dep.Sum,
			Version: dep.Version,
		}
	}

	resp := GetNodeInfoResponse{
		DefaultNodeInfo: protoNodeInfo,
		ApplicationVersion: &VersionInfo{
			AppName:          nodeInfo.AppName,
			Name:             nodeInfo.Name,
			GitCommit:        nodeInfo.GitCommit,
			GoVersion:        nodeInfo.GoVersion,
			Version:          nodeInfo.Version,
			BuildTags:        nodeInfo.BuildTags,
			BuildDeps:        deps,
			CosmosSdkVersion: nodeInfo.CosmosSdkVersion,
		},
	}
	return &resp, nil
}

func (s queryServer) ABCIQuery(ctx context.Context, req *ABCIQueryRequest) (*ABCIQueryResponse, error) {
	if s.queryFn == nil {
		return nil, status.Error(codes.Internal, "ABCI Query handler undefined")
	}
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}
	if len(req.Path) == 0 {
		return nil, status.Error(codes.InvalidArgument, "empty query path")
	}

	if path := baseapp.SplitABCIQueryPath(req.Path); len(path) > 0 {
		switch path[0] {
		case baseapp.QueryPathApp, baseapp.QueryPathStore, baseapp.QueryPathP2P, baseapp.QueryPathCustom:
			// valid path

		default:
			// Otherwise, error as to prevent either valid gRPC service requests or
			// bogus ABCI queries.
			return nil, status.Errorf(codes.InvalidArgument, "unsupported ABCI query path: %s", req.Path)
		}
	}

	res, err := s.queryFn(ctx, req.ToABCIRequestQuery())
	if err != nil {
		return nil, err
	}
	return FromABCIResponseQuery(res), nil
}

// GetBlockResults implements ServiceServer.GetBlockResults
func (s queryServer) GetBlockResults(ctx context.Context, req *GetBlockResultsRequest) (*GetBlockResultsResponse, error) {
	blockHeight, err := getBlockHeight(ctx, s.clientCtx)
	if err != nil {
		return nil, err
	}

	if req.Height > blockHeight {
		return nil, status.Error(codes.InvalidArgument, "requested block height is bigger than the chain length")
	}

	return getBlockResultsResponse(ctx, s.clientCtx, &req.Height)
}

// GetLatestBlockResults implements ServiceServer.GetLatestBlockResults
func (s queryServer) GetLatestBlockResults(ctx context.Context, _ *GetLatestBlockResultsRequest) (*GetLatestBlockResultsResponse, error) {
	return getLatestBlockResultsResponse(ctx, s.clientCtx)
}

func getBlockResultsResponse(ctx context.Context, clientCtx client.Context, height *int64) (*GetBlockResultsResponse, error) {
	results, err := getBlockResults(ctx, clientCtx, height)
	if err != nil {
		return nil, err
	}

	// Convert FinalizeBlockEvents from []Event to []*Event
	events := make([]*abci.Event, len(results.FinalizeBlockEvents))
	for i := range results.FinalizeBlockEvents {
		events[i] = &results.FinalizeBlockEvents[i]
	}

	// Convert ValidatorUpdates from []ValidatorUpdate to []*ValidatorUpdate
	valUpdates := make([]*abci.ValidatorUpdate, len(results.ValidatorUpdates))
	for i := range results.ValidatorUpdates {
		valUpdates[i] = &results.ValidatorUpdates[i]
	}

	return &GetBlockResultsResponse{
		Height:                results.Height,
		TxsResults:            results.TxsResults,
		FinalizeBlockEvents:   events,
		ValidatorUpdates:      valUpdates,
		ConsensusParamUpdates: results.ConsensusParamUpdates,
		AppHash:               results.AppHash,
	}, nil
}

func getLatestBlockResultsResponse(ctx context.Context, clientCtx client.Context) (*GetLatestBlockResultsResponse, error) {
	results, err := getBlockResults(ctx, clientCtx, nil)
	if err != nil {
		return nil, err
	}

	// Convert FinalizeBlockEvents from []Event to []*Event
	events := make([]*abci.Event, len(results.FinalizeBlockEvents))
	for i := range results.FinalizeBlockEvents {
		events[i] = &results.FinalizeBlockEvents[i]
	}

	// Convert ValidatorUpdates from []ValidatorUpdate to []*ValidatorUpdate
	valUpdates := make([]*abci.ValidatorUpdate, len(results.ValidatorUpdates))
	for i := range results.ValidatorUpdates {
		valUpdates[i] = &results.ValidatorUpdates[i]
	}

	return &GetLatestBlockResultsResponse{
		Height:                results.Height,
		TxsResults:            results.TxsResults,
		FinalizeBlockEvents:   events,
		ValidatorUpdates:      valUpdates,
		ConsensusParamUpdates: results.ConsensusParamUpdates,
		AppHash:               results.AppHash,
	}, nil
}

// RegisterTendermintService registers the CometBFT queries on the gRPC router.
func RegisterTendermintService(
	clientCtx client.Context,
	server gogogrpc.Server,
	iRegistry codectypes.InterfaceRegistry,
	queryFn abciQueryFn,
) {
	RegisterServiceServer(server, NewQueryServer(clientCtx, iRegistry, queryFn))
}

// RegisterGRPCGatewayRoutes mounts the CometBFT service's GRPC-gateway routes on the
// given Mux.
func RegisterGRPCGatewayRoutes(clientConn gogogrpc.ClientConn, mux *runtime.ServeMux) {
	_ = RegisterServiceHandlerClient(context.Background(), mux, NewServiceClient(clientConn))
}
