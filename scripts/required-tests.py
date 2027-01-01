"""Require a single successful terminal event per named Go test."""
import json
import subprocess
import sys

required = {
    "report": [
        "TestBuildOfficialPassConsistencyAndArtifacts",
        "TestCompiledVerifierOverlaysClassifyAsFail",
        "TestExecutableVerifyReportThreeExitStatesViaOverlay",
        "TestNegativeControlsFailAndInvalidExitCodes",
    ],
    "policy": [
        "TestAllRuleOrdersAndWriteFloor",
        "TestDefaultDomain",
        "TestInvalidPolicies",
        "TestPolicyReplayDivergenceConditionalSuffixAndIndependentBranch",
        "TestPolicyReplayIdenticalBaselineAndDeterminism",
        "TestPolicyReplayMissingInputExpiryDuplicateRevisionAndInvalid",
        "TestPolicyReplayTaskQuotaDependenciesAndPayloadBinding",
        "TestReplayDecisionLifetime",
        "TestReplayEqualLengthPayload",
        "TestTrustedTicketReplacesDefault",
    ],
    "hostcontract": [
        "TestRealStdioHostAdapterDiscoveryAndProtocolCheck",
        "TestSDKHostContractOperationsAAndBWithReconnect",
    ],
    "faultmatrix": [
        "TestCompiledRecoveryEvidence",
        "TestEvidenceBounds",
        "TestFaultMatrixDetectsDuplicateSendDespiteSingleEffect",
        "TestFaultMatrixManifestReconcilesAndRepeatsDeterministically",
        "TestFaultMatrixScoreBarrierRejectsSignalReplayAndMissingData",
        "TestFaultMatrixSixSubprocessBarriersSmoke",
    ],
    "perf": [
        "TestInvalidOptions",
        "TestMicroFailures",
        "TestPerfSmokeAccountingAndDescriptiveLabels",
        "TestPerfUnwritableJournalFailsClosed",
    ],
    "budget": [
        "TestBudgetCeilingRoundingOverflowAndInvalidPrice",
        "TestBudgetCrossProcessRaceAndCorruptStateAndPersistRollback",
        "TestBudgetDefaultDisabledEvenWithEnvKey",
        "TestBudgetExactBoundaryConcurrentRaceAndParamMismatch",
        "TestBudgetRestartLoweredLimitBlocksReserveAndPreReservedIssue",
        "TestBudgetRestartNoAutoRefundDelayedConflictAndOverageFreeze",
        "TestBudgetSettlesWithReservedPriceSnapshotNotNewConfigPrice",
        "TestBudgetTwoInstancesShareFileAndBlockDoubleSpend",
        "TestRejectMalformedExistingState",
        "TestStaleWorkerAndStateLoss",
    ],
    "pilot": [
        "TestLoopbackAndReplay",
        "TestPilotLocalSkipPaidRefusalBudgetAndFaultClasses",
        "TestPilotScriptedBaselineAndMinimizedTrace",
    ],
}
expected = {("github.com/dehuixu2002/WriteWitness/internal/" + p, t)
            for p, tests in required.items() for t in tests}


def verify(events):
    seen = {key: [] for key in expected}
    for e in events:
        if "Test" not in e:
            continue
        if e["Action"] in ("skip", "fail"):
            raise ValueError(e["Action"] + " " + e["Test"])
        if e["Action"] in ("run", "pass") and "/" not in e["Test"]:
            key = (e["Package"], e["Test"])
            if key not in seen:
                raise ValueError("unexpected test " + str(key))
            seen[key].append(e["Action"])
    bad = [k for k, events in seen.items() if events != ["run", "pass"]]
    if bad:
        raise ValueError("missing or duplicate test events " + str(bad))


def main():
    good = [dict(Package=p, Test=t, Action=a) for p, t in expected for a in ("run", "pass")]
    verify(good)
    for bad in ([], good[2:], good + good, *([*good[:-1], dict(good[-1], **change)]
                for change in (dict(Action="skip"), dict(Action="fail"), dict(Test="renamed"), dict(Package="wrong")))):
        try:
            verify(bad)
        except ValueError:
            continue
        sys.exit("inventory negative control failed")
    pattern = "^(" + "|".join(sorted(t for _, t in expected)) + ")$"
    out = subprocess.check_output(["go", "test", "-json", "-count=1", "-run", pattern,
                                   *["./internal/" + p for p in required]])
    verify(map(json.loads, out.splitlines()))
    print("Required Go tests passed:", len(expected))


if __name__ == "__main__":
    main()
