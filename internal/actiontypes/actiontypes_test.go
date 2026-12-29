package actiontypes

import "testing"

func TestNormalize(t *testing.T) {
	for raw, want := range map[string]string{
		"order":                   "order",
		"outcomeDeploy":           "outcomeDeploy",
		"trailingStop":            "trailingStop",
		"validatorL1Status":       "validatorL1Status",
		"voteAbciDigest":          "voteAbciDigest",
		"cDeposit":                "cDeposit",
		"cDeposit2":               "cDeposit2",
		"govPropose":              "govPropose",
		"govVote":                 "govVote",
		"cUserModify":             "cUserModify",
		"cUserModify2":            Other,
		"setAuthState":            "setAuthState",
		"approveAgentAndIp":       "approveAgentAndIp",
		"setAgentApprovedIp":      "setAgentApprovedIp",
		"setAgentApprovedIP":      Other,
		"setBroadcasterValidator": "setBroadcasterValidator",
		"cDeposit3":               Other,
		"":                        Other,
		"bogusAction":             Other,
	} {
		got, _ := Normalize(raw)
		if got != want {
			t.Errorf("Normalize(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestCategory(t *testing.T) {
	for action, want := range map[string]string{
		"trailingStop":            "trading",
		"outcomeDeploy":           "deployment",
		"order":                   "trading",
		"usdSend":                 "transfer",
		"noop":                    "system",
		"validatorL1Status":       "governance",
		"voteAbciDigest":          "governance",
		"cDeposit":                "transfer",
		"cDeposit2":               "transfer",
		"govPropose":              "governance",
		"govVote":                 "governance",
		"cUserModify":             "settings",
		"setAuthState":            "settings",
		"approveAgentAndIp":       "settings",
		"setAgentApprovedIp":      "settings",
		"setBroadcasterValidator": "settings",
		Other:                     Other,
	} {
		if got := Category(action); got != want {
			t.Errorf("Category(%q) = %q, want %q", action, got, want)
		}
	}
}
