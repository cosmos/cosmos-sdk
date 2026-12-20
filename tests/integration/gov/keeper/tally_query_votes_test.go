package keeper_test

import (
	"testing"

	"gotest.tools/v3/assert"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/gov/keeper"
	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
)

// TestTallyResultQueryKeepsVotes checks that querying TallyResult with a
// writable context does not delete the votes of a proposal in voting period.
func TestTallyResultQueryKeepsVotes(t *testing.T) {
	f := initFixture(t)
	ctx := f.ctx
	addrs, _ := createValidators(t, f, []int64{5, 5, 5})

	proposal, err := f.govKeeper.SubmitProposal(ctx, TestProposal, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposal.Status = v1.StatusVotingPeriod
	assert.NilError(t, f.govKeeper.SetProposal(ctx, proposal))
	for _, a := range addrs {
		assert.NilError(t, f.govKeeper.AddVote(ctx, proposal.Id, a, v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	}

	countVotes := func() int {
		n := 0
		err := f.govKeeper.Votes.Walk(ctx, nil, func(key collections.Pair[uint64, sdk.AccAddress], _ v1.Vote) (bool, error) {
			if key.K1() == proposal.Id {
				n++
			}
			return false, nil
		})
		assert.NilError(t, err)
		return n
	}

	before := countVotes()
	assert.Equal(t, before, len(addrs))

	resp, err := keeper.NewQueryServer(f.govKeeper).TallyResult(ctx, &v1.QueryTallyResultRequest{ProposalId: proposal.Id})
	assert.NilError(t, err)
	assert.Equal(t, resp.Tally.YesCount, "15000000")
	assert.Equal(t, countVotes(), before)
}
