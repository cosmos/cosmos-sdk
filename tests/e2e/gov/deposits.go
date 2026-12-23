package gov

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/testutil"
	clitestutil "github.com/cosmos/cosmos-sdk/testutil/cli"
	"github.com/cosmos/cosmos-sdk/testutil/network"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authcli "github.com/cosmos/cosmos-sdk/x/auth/client/cli"
	"github.com/cosmos/cosmos-sdk/x/gov/client/cli"
	govclitestutil "github.com/cosmos/cosmos-sdk/x/gov/client/testutil"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

type DepositTestSuite struct {
	suite.Suite

	cfg     network.Config
	network *network.Network
}

func NewDepositTestSuite(cfg network.Config) *DepositTestSuite {
	return &DepositTestSuite{cfg: cfg}
}

func (s *DepositTestSuite) SetupSuite() {
	s.T().Log("setting up test suite")

	var err error
	s.network, err = network.New(s.T(), s.T().TempDir(), s.cfg)
	s.Require().NoError(err)
}

func (s *DepositTestSuite) submitProposal(val *network.Validator, initialDeposit sdk.Coin, name string) uint64 {
	var exactArgs []string

	if !initialDeposit.IsZero() {
		exactArgs = append(exactArgs, fmt.Sprintf("--%s=%s", cli.FlagDeposit, initialDeposit.String()))
	}

	out, err := govclitestutil.MsgSubmitLegacyProposal(
		val.ClientCtx,
		val.Address.String(),
		fmt.Sprintf("Text Proposal %s", name),
		"Where is the title!?",
		v1beta1.ProposalTypeText,
		exactArgs...,
	)
	s.Require().NoError(err)
	var broadcast sdk.TxResponse
	s.Require().NoError(val.ClientCtx.Codec.UnmarshalJSON(out.Bytes(), &broadcast), out.String())
	s.Require().Equal(uint32(0), broadcast.Code, broadcast.RawLog)

	// Read the proposal id from the committed tx. The tx can land a block
	// later than expected, and the proposal list then still ends with the
	// proposal of an earlier test.
	var txRes sdk.TxResponse
	s.Require().NoError(s.network.RetryForBlocks(func() error {
		out, err := clitestutil.ExecTestCLICmd(val.ClientCtx, authcli.QueryTxCmd(),
			[]string{broadcast.TxHash, fmt.Sprintf("--%s=json", flags.FlagOutput)})
		if err != nil {
			return err
		}
		return val.ClientCtx.Codec.UnmarshalJSON(out.Bytes(), &txRes)
	}, 10))
	s.Require().Equal(uint32(0), txRes.Code, txRes.RawLog)

	for _, event := range txRes.Events {
		if event.Type != govtypes.EventTypeSubmitProposal {
			continue
		}
		for _, attr := range event.Attributes {
			if attr.Key == govtypes.AttributeKeyProposalID {
				id, err := strconv.ParseUint(attr.Value, 10, 64)
				s.Require().NoError(err)
				return id
			}
		}
	}
	s.FailNow("submit_proposal event not found", "tx %s", broadcast.TxHash)
	return 0
}

func (s *DepositTestSuite) TearDownSuite() {
	s.T().Log("tearing down test suite")
	s.network.Cleanup()
}

func (s *DepositTestSuite) TestQueryDepositsWithInitialDeposit() {
	val := s.network.Validators[0]
	depositAmount := sdk.NewCoin(s.cfg.BondDenom, v1.DefaultMinDepositTokens)

	// submit proposal with an initial deposit
	id := s.submitProposal(val, depositAmount, "TestQueryDepositsWithInitialDeposit")
	proposalID := strconv.FormatUint(id, 10)

	// query deposit
	deposit := s.queryDeposit(val, proposalID, false, "")
	s.Require().NotNil(deposit)
	s.Require().Equal(depositAmount.String(), sdk.Coins(deposit.Deposit.Amount).String())

	// query deposits
	deposits := s.queryDeposits(val, proposalID, false, "")
	s.Require().NotNil(deposits)
	s.Require().Len(deposits.Deposits, 1)
	// verify initial deposit
	s.Require().Equal(depositAmount.String(), sdk.Coins(deposits.Deposits[0].Amount).String())
}

func (s *DepositTestSuite) TestQueryProposalAfterVotingPeriod() {
	val := s.network.Validators[0]
	depositAmount := sdk.NewCoin(s.cfg.BondDenom, v1.DefaultMinDepositTokens.Sub(math.NewInt(50)))

	// submit proposal with an initial deposit
	id := s.submitProposal(val, depositAmount, "TestQueryProposalAfterVotingPeriod")
	proposalID := strconv.FormatUint(id, 10)

	// query proposal
	resp, err := testutil.GetRequest(fmt.Sprintf("%s/cosmos/gov/v1/proposals/%s", val.APIAddress, proposalID))
	s.Require().NoError(err)
	var proposal v1.QueryProposalResponse
	err = s.cfg.Codec.UnmarshalJSON(resp, &proposal)
	s.Require().NoError(err)
	s.Require().Equal(id, proposal.Proposal.Id)

	// the proposal is deleted once the deposit period ends without the minimum deposit
	s.Require().Eventually(func() bool {
		resp, err := testutil.GetRequest(fmt.Sprintf("%s/cosmos/gov/v1/proposals/%s", val.APIAddress, proposalID))
		return err == nil && strings.Contains(string(resp), fmt.Sprintf("proposal %s doesn't exist", proposalID))
	}, time.Minute, time.Second, "proposal %s still exists after the deposit period", proposalID)

	// query deposits
	deposits := s.queryDeposits(val, proposalID, false, "")
	s.Require().Len(deposits.Deposits, 0)
}

func (s *DepositTestSuite) queryDeposits(val *network.Validator, proposalID string, exceptErr bool, message string) *v1.QueryDepositsResponse {
	s.Require().NoError(s.network.WaitForNextBlock())

	resp, err := testutil.GetRequest(fmt.Sprintf("%s/cosmos/gov/v1/proposals/%s/deposits", val.APIAddress, proposalID))
	s.Require().NoError(err)

	if exceptErr {
		s.Require().Contains(string(resp), message)
		return nil
	}

	var depositsRes v1.QueryDepositsResponse
	err = val.ClientCtx.Codec.UnmarshalJSON(resp, &depositsRes)
	s.Require().NoError(err)

	return &depositsRes
}

func (s *DepositTestSuite) queryDeposit(val *network.Validator, proposalID string, exceptErr bool, message string) *v1.QueryDepositResponse {
	s.Require().NoError(s.network.WaitForNextBlock())

	resp, err := testutil.GetRequest(fmt.Sprintf("%s/cosmos/gov/v1/proposals/%s/deposits/%s", val.APIAddress, proposalID, val.Address.String()))
	s.Require().NoError(err)

	if exceptErr {
		s.Require().Contains(string(resp), message)
		return nil
	}

	var depositRes v1.QueryDepositResponse
	err = val.ClientCtx.Codec.UnmarshalJSON(resp, &depositRes)
	s.Require().NoError(err)

	return &depositRes
}
