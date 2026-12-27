package searchindex_test

// Gobierno de los ADR (NUCLEO.md §3, «ADRs que se cumplen»; plan 007): cada ADR
// de docs/adr declara su estado y una sección «Verificación» con los tests o
// comandos que lo verifican, y cada uno que nombra existe en el repo y lo corre
// Go o make. Un ADR «Aceptado» sin verificación existente hace fallar make
// check; un ADR solo puede declararse Aceptado si CI corre esa verificación en
// verde. La lógica está en adr_check_test.go; aquí, el repo real y los casos
// sintéticos del plan 007 §4.2.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// wantADRCitations son las citas de la «Verificación» de cada ADR, escritas a
// mano leyendo el ADR (plan 007 §4.3), en orden de aparición. Si un ADR cambia
// su verificación, este mapa cambia con él.
var wantADRCitations = map[string][]string{
	"001-tipos-por-tipo-de-parametro.md": {
		"TestDateParamTypesCovered", "TestSpecCompartmentLinkedRuleFollowsTheCanonical", "TestSpecCompartmentSelf",
		"TestExtractContainedIndexesEachContained", "TestSourceValues", "FuzzNormalizeString",
		"make check-packages", "TestOfficialExamples*", "TestReferenceDisplay", "TestIdentifierAssignerDisplay",
		"TestWarningKinds", "TestWarningKindsByCase", "TestSourceCompleteness",
		"TestSpecMatchTokenOnStringIsCaseInsensitive", "TestMatchOracle", "TestSpecMatchInOnBooleanToken",
		"TestSpecMatchInNeedsValueSet", "TestSpecMatchPipeForbidden", "TestSpecMatchInvalidQueryIsOrderIndependent",
	},
	"002-gramatica-de-referencias.md": {
		"TestParseReference", "FuzzParseReference", "TestSpecReferenceTable",
		"TestReferenceForms", "TestReferenceTypeValidated", "TestReferenceContained", "TestReferenceCanonical",
		"TestFHIRNamesOnlyInADR001", "TestSourceCompleteness",
		"TestSpecReferenceFragmentForms", "TestSpecReferenceValueFragment", "TestSpecReferenceFragmentExtract", "TestSpecReferenceFragmentOldResult",
		"TestSpecContainedInAnotherResourceIsUnknown", "TestChainOracle", "TestIncludeOracle", "make check-packages",
	},
	"003-catalogo-del-generador.md": {
		"TestPrimitiveValuesMatchRegex", "TestNodesResolve", "TestFHIRNamesOnlyInCatalog",
		"TestTextValuesUniquePerPath", "TestDeterministic",
		"TestBindingNodesComeFromTheirValueSet", "TestInstancesHaveAllVariants",
		"TestGeneratedResources", "TestCanonicalsUseThePlaceholderBase", "TestCodingVersionOnlyOnFillers",
		"make check-packages",
	},
	"004-divergencias-del-validador.md": {
		"TestJudgeFixture", "TestLoadDivergencesRejects",
		"TestReadVerdictsAcceptsExplainedNoVerdict", "TestPolicyHashSeesExceptionFlag",
		"make hl7",
	},
	"005-resource-id-en-r4.md": {
		"TestResourceIDHasTheIDGrammar", "TestFHIRNamesOnlyInCatalog", "make mutations",
	},
	"006-composicion-de-valuesets.md": {
		"TestGenPackagesArePinned", "TestLoadPrecedence", "TestTerminologyDefinesNoTypes",
		"TestVersionedIncludeFallsBack", "TestExpansionWithinOfficialExpansion", "TestExcludeIsApplied",
		"TestExcludeOfAPartialValueSet", "TestExcludeOfAnotherVersionIsNoCycle",
		"TestBindingVersionFallbackIsRecorded", "TestFallbackOfANonWinningVersionIsRecorded",
		"TestIncludeIntersectsItsValueSets", "TestIncludeOfValueSetsOnlyIntersects",
		"TestWholeSystemOfUnloadedCodeSystem", "TestLanguageAndMimeTypeFromEnumeratedCodes", "TestNotWholeSystem",
		"make mutations",
	},
	"007-attachment-size-y-hash.md": {
		"TestAttachmentDigest", "TestAttachmentSizeAndHashFromData", "make check-hl7",
		"make mutations",
	},
	"008-fechas.md": {
		"TestDatePrecisionIntervals", "TestDateTimeWithTime", "TestInstant",
		"TestDateFormsInvalidForTheirType", "TestUnparseableDates",
		"TestDatesInTheCallZone", "TestPeriod", "TestTiming",
		"TestDateOnStringIsUnsupported", "TestDateOnAgeIsUnsupported",
		"TestLocalDayBounds", "TestLocalDaysBounds", "TestNextCalendarDay",
		"TestLocalDaysCoverTheirDate", "TestLocalDayBoundsMatchBruteForce",
		"TestZoneBoundsDefect", "TestZoneDataDefectIsReported",
		"TestDateFormsMatchRegex",
		"TestDateParamTypesCovered", "TestElementTypes",
		"TestNoDateValueDropped", "TestSyntheaVolume", "TestSilentDateDropsSeesIdenticalValues",
		"TestFhirpathInvalidFormsKnownLoss",
		"TestGeneratedResources",
		"TestDateMetamorphicEquivalentForms", "TestDateMetamorphicZoneShift", "FuzzDateRange",
		"TestDateValueMatchesExtract", "TestDateValueMatchesExtractOfficialExamples",
		"TestDateValueSpecCases", "TestDateValuePrecisionsAndOffsets", "TestDateValueZones",
		"TestDateValueValidation", "TestDateValueOutputLimits", "TestDateValueErrors",
		"TestDateValueExtractUnchanged", "FuzzDateValueRange",
		"make mutations",
	},
	"009-colisiones-de-codigo.md": {
		"TestFromContextTranslates", "TestEveryStepIsTranslatedOrFails", "TestMatchesFhirpkgOracle",
		"TestLoadRespectsParamsAsGiven", "TestTwoVersionsOfAURLFailClosed", "TestResolutionRules",
		"TestCoreWinsAmongTheSameLevel", "TestBlockedPairWithOneCandidateIsKept", "TestSelectionDiagnostics",
		"TestLoserOnlyLeavesTheTypeWhereItLoses", "TestSingleCandidateIsNotAConflict",
		"TestAbsentExperimentalIsNotExperimentalPerSeries", "TestResolutionMetamorphic",
		"TestEqualComparesEffectiveResolution", "TestCoreConflictsResolvedByExperimental",
		"TestCoreFilterIsUnresolved", "TestCoreTextIsResolvedByClosestBase", "TestCoreConflictCodes",
		"TestUSCoreWithoutSelection", "TestUSCoreWithSelection", "TestSelectResourceIDOverUSCorePatientID",
		"TestCARINBB", "TestR5Guide", "TestEmbeddedAgainstGoldBefore009", "TestEmbeddedMatchesLocks",
		"TestArraysAndBindingsMatchASpecReader", "TestUnsupportedFilterConflict",
		"TestNewReportsUnresolvedConflicts", "TestUnsupportedJSONOmitsNewFields",
		"TestUnsupportedFromContextEqualsTheMinimalReading", "TestUSCoreCoreFirstIndexesTheCode",
		"TestCARINUnresolvedCodeGoesToUnsupported", "TestUSCoreSelectIndexesTheCode", "TestFHIRNamesOnlyInADR001",
		"make mutations",
	},
	"010-modificadores-de-busqueda.md": {
		"TestModifierMatrixIsComplete", "TestModifierMatrix", "TestControlParametersAreNotFilters", "TestControlParametersR5Results", "TestAllResourceParametersWithoutDefinition", "TestParseDateApproxFarDates", "TestParseDateApproxNeverInverts", "TestNumberApprox", "TestParseDateValue",
		"TestParseKeyDestinations", "TestParseAmbiguousAndUnsupported", "TestParseBelowCanonical",
		"TestParseReference", "TestParseMissing", "TestParseR5OnlyModifiers", "TestParseModifierErrors",
		"TestNoSilentWidening", "FuzzParse", "TestFHIRNamesOnlyInADR001",
		"TestSpecMatch*", "TestModifierMatrix", "TestNoSilentWideningMatch", "TestMatchMetamorphic*",
		"TestSpecMatchNotInOR", "TestSpecMatchInOnBooleanToken",
		"TestMatchOracle", "make check-packages", "TestRoundTrip", "FuzzMatch", "TestCodeImplicitSystemKnownLoss", "make mutations",
	},
	"011-prefijos-y-valores-de-consulta.md": {
		"TestParseNumberValue", "TestNumberApprox", "TestParseDateValue", "TestParseDateFractionsByVersion",
		"TestParsedDateRange", "TestParseTokenValue", "TestParseOfTypeValue", "TestParseQuantityValue",
		"TestParseReferenceValue", "TestParseURIValue", "TestSplitPrefix",
		"TestParseNumber", "TestParseDateInterval", "TestParseDateUsesTenantZone", "TestParseDateApprox",
		"TestParseDateErrors", "TestParseDateFractionByVersion", "TestParseQuantity", "TestParseToken", "TestParseComposite",
		"TestParsePrefixesFromComparator", "TestParseComparatorRestrictsAndAbsentMeansNone", "TestComparatorAndModifier", "make check-packages",
		"TestParseEscapes", "TestParseEscapeRoundTrip", "TestParseORSplitIsEquivalent", "TestParseOrderDoesNotChangeFilters",
		"TestParseR4AndR4BAgree", "FuzzParse", "FuzzEscape", "make bench",
		"TestSpecMatchNumber", "TestSpecMatchDate", "TestSpecMatchQuantity", "make bench", "TestFHIRNamesOnlyInADR001", "make mutations",
		"TestSpecMatchQuantityCanonicalSystem", "TestSpecMatchQuantityApproxOpenEndpoints", "TestSpecMatchQuantityCanonicalPrefixes",
		"TestSpecMatchCanonicalWithQueryOrFragment", "TestParseReferenceValue",
	},
	"012-busqueda-entre-recursos.md": {
		"TestSpecChainJoeAndJane", "TestSpecChainSeveralTargets", "TestSpecChainErrors",
		"TestSpecChainReferenceWithoutTarget", "TestSpecChainThreeLevelsRepeatedIDs",
		"TestSpecChainModifierInsideTheChain", "TestSpecChainUnfollowableReferences",
		"TestSpecChainReferenceToAnotherResourcesContained", "TestSpecChainVersionedReference",
		"TestSpecChainCompleteness", "TestSpecChainNeedsResources", "TestSpecChainKeyDestinations",
		"TestSpecChainDeclarationDoesNotRestrict", "TestSpecHasBasics", "TestSpecHasUsesTheNamedParameter",
		"TestSpecHasNested", "TestSpecHasMixedForm", "TestSpecHasValidation",
		"TestSpecHasNeedsIdentityAndResources", "TestSpecHasCompleteness", "TestSpecHasUsesTheBase",
		"TestSpecCompartmentChainedBranches", "TestSpecCompartmentRowWithModifier",
		"TestSpecCompartmentVersionedReference", "TestSpecCompartmentOwnerIsNotChecked",
		"TestSpecCompartmentImplicitRootR5", "TestSpecContainedSiblings",
		"TestSpecContainedCanonicalFragment", "TestSpecContainedEscapedKey",
		"TestSpecHasContainedSelfReference", "TestSpecIdentityNeedsTypeAndID",
		"TestSpecChainEmptyTypeModifier", "TestParseReadsEachTypeOnce", "TestSpecHasContainedCanonicalFragment",
		"TestSpecCompartmentPrunesBeforeValues", "TestSpecParseLeavesOwnTheirSlices",
		"TestSpecCompartmentEmptyTrailingModifier", "TestExtractContainedContainerID",
		"TestSpecCompartmentThreeLinkRowPrunesBranches", "TestSpecCompartmentContainerRefIsContainerIdentity",
		"TestSpecCompartmentDefinitionIsCopiedByParse", "TestSpecContainedChain",
		"TestSpecContainedSiblingAndContainer", "TestSpecContainedOldIndex", "TestSpecContainedHas",
		"TestSpecContainedOfAServerTarget", "TestExtractContainedIndexesEachContained",
		"TestExtractContainedWithoutContained", "TestExtractContainedEdgeCases",
		"TestExtractContainedSiblings", "TestExtractContainedEscapedKey",
		"TestExtractContainedWarningsStayWithTheContained", "TestExtractContainedAbsentFromType", "TestResultRoundTripOldAndNew",
		"TestSpecCompartmentDirectParams", "TestSpecCompartmentSelf", "TestSpecCompartmentNeedsIdentity",
		"TestSpecCompartmentValidation", "TestSpecCompartmentChainedParam",
		"TestSpecCompartmentCurrentVersionsOnly", "TestSpecCompartmentLinkedPatients",
		"TestSpecCompartmentLinkedRuleFollowsTheCanonical", "TestCompartmentEmbeddedMatchesSpecReader",
		"TestCompartmentSpecRows", "TestCompartmentFromContext", "TestCompartmentDataRoundTrip",
		"TestCompartmentAccessorsReturnCopies", "TestCompartmentDuplicateURLRejected",
		"TestChainMetamorphicSubset", "TestChainMetamorphicUntypedIsUnionOfTyped",
		"TestChainMetamorphicOrderAndOR", "TestChainMetamorphicHas", "FuzzParseChains", "FuzzMatchChains",
		"TestChainOracle", "make check-packages", "TestFHIRNamesOnlyInADR001", "make mutations",
	},
	"013-version-de-canonical-near-y-control.md": {
		"TestSpecCanonicalFragmentIsSeparated", "TestSpecCanonicalPartsReadsOldIndexes", "TestSpecCanonicalVersionOldIndexes", "TestSpecCanonicalVersionCovers",
		"TestSpecCanonicalVersionUrlSearch", "TestSpecCanonicalVersionOr", "TestSpecCanonicalVersionReferences", "TestSpecCanonicalVersionChained",
		"TestSpecCanonicalVersionParsedValue", "TestSpecCanonicalVersionInvalidValues", "TestSpecCanonicalVersionOnlyOnCanonicalTypes", "TestSpecCanonicalVersionNeedsTheVersionParameter",
		"TestSpecCanonicalVersionWithoutCanonicalTypes", "TestSpecCanonicalVersionModifiersKeepThePipeAsText", "TestSpecCanonicalVersionAbove", "TestSpecCanonicalSpecTypesMatchTheSpecText",
		"TestSpecCanonicalTypesFromPackagesR5", "TestSpecCanonicalTypesWithoutProvider", "TestSpecControlPresentationParametersAreDelivered", "TestSpecControlDoesNotChangeWhatMatches",
		"TestSpecContainedParameters", "TestSpecControlWithErrorsIsNotMatchable", "TestSpecControlInsideChainsAndDeferred", "TestControlParametersAreNotFilters",
		"TestControlParametersR5Results", "TestSpecNearParse", "TestSpecNearInvalid", "TestSpecNearNoModifiers",
		"TestSpecNearDefaultDistance", "TestSpecNearDistanceBorders", "TestSpecNearEquatorArc", "TestSpecNearUnitsAreEquivalent",
		"TestSpecNearZeroRadiusIsGeographicEquality", "TestSpecNearToleranceOnlyWithRadius", "TestSpecNearAntipodes", "TestSpecNearSeveralPoints",
		"TestSpecNearDistance", "TestSpecNearOutOfRangeDoesNotMatch", "TestSpecNearWithoutPosition", "TestSpecNearChained",
		"TestSpecNearCombinesWithOtherFilters", "TestSpecNearAntipodalArcIsExact", "TestSpecNearGreatCircleAntipodesAreNeverNaN", "TestSpecExtractCoordinatesRange",
		"TestSpecIsNearParameter", "TestMatchOracle", "TestRoundTrip", "TestSourceCompleteness",
		"make check-packages",
		"TestSpecSortParse", "TestSpecSortScoreKeepsItsPosition", "TestSpecSortInvalid", "TestSpecSortRepeatedConcatenates",
		"TestSpecSortNearNeedsNearInAnyOrder", "TestSpecSortUnknownKeys", "TestSpecSortTextModifier",
		"TestSpecSortString", "TestSpecSortMultipleValues", "TestSpecSortPriority", "TestSpecSortDatePeriods",
		"TestSpecSortDatePrecisions", "TestSpecSortDateOpenEndpointsAreInfinities", "TestSpecSortToken", "TestSpecSortTokenText", "TestSpecSortReference",
		"TestSpecSortNumberAndURI", "TestSpecSortQuantity", "TestSpecSortQuantityRangeAndComparator", "TestSpecSortQuantityOpenRange",
		"TestSpecSortNear", "TestSpecSortNearGeneratedDistances", "TestSpecSortTotalOrder", "TestSpecSortKeyColumns",
		"TestSpecSortIncompleteGivesANote", "FuzzParseSort", "TestSortOracle", "make check-packages",
		"TestFHIRNamesOnlyInADR001",
		"TestSpecIncludeForward", "TestSpecIncludeReverse", "TestSpecIncludeIterate", "TestSpecIncludeIterateOtherType",
		"TestSpecIncludeWildcard", "TestSpecIncludeParseErrors", "TestSpecIncludeIsNotAFilter", "TestSpecIncludeVersions",
		"TestSpecIncludeLimits", "TestSpecIncludeNeedsResources", "TestSpecIncludeReturnsResourcesErrors", "TestSpecIncludeBatches",
		"TestSpecIncludeCanonical", "TestSpecIncludeCanonicalWithoutSupport", "TestSpecIncludeCanonicalReverse", "TestSpecIncludeReverseIterateKeepsDeclaredTargets",
		"FuzzParseInclude", "TestIncludeOracle", "make check-packages",
		"TestSpecHierarchyBelowAndAbove", "TestSpecHierarchyOnTheHierarchyParameter", "TestSpecHierarchyCyclesTerminate",
		"TestSpecHierarchyLimitIsIndeterminate", "TestSpecHierarchyNeedsResources", "TestSpecHierarchyParseErrors", "TestSpecHierarchyDefinitions",
		"TestSpecHierarchyIncompleteReferrers", "TestSpecHierarchyAncestorsStayInTheType",
		"TestSpecContainedModesCrossedWithType", "TestSpecContainedSameLocalIDInTwoContainers", "TestSpecContainedWithoutIDReferencingTheContainer",
		"TestSpecContainedOldResultIsIndeterminate", "TestSpecContainedNeedsTheContainerIdentity", "TestSpecContainedChainsAndHasInsideContents",
		"TestSpecContainedCompartments", "TestSpecContainedNotRecursive", "TestSpecContainedInPageOfInclude", "TestSpecContainedHasOnAnOldResult",
		"TestSpecContainedWithoutIDIsNotReferredByTheContainerReference", "TestExtractContainedByPosition", "TestResultRoundTripContainedByPosition",
		"TestChainOracle", "make check-packages",
		"TestSpecNearDistanceIsMinimumOverAllFiltersAndPermutations", "TestSpecSortCanonicalTextIsTheSameInOldAndNewResults",
		"TestSpecIncludeCanonicalCandidatesAreTargetsOfTheParameter", "TestSpecMemoryResourcesByCanonicalHonoursTypes",
		"TestSpecRevIncludeWildcardEnumeratesConcreteTypes", "TestSpecRevIncludeCanonicalOnlyForCanonicalTypes",
		"TestSpecHierarchyVersionedQueryFollowsOnlyMatchingEdges",
		"TestNoVersionFamilyBranchesInProductionCode", "TestEmbeddedHierarchiesAndResourceTypesMatchASpecReader",
		"TestFromContextDoesNotClaimThereAreNoHierarchies",
		"TestSpecRevIncludeCanonicalFragmentNeedsTheContainedChild", "TestSpecHierarchyAboveVersionedFallbackIsIndeterminate",
		"TestSpecCanonicalURNWithFragmentMatchesItself",
		"TestKnownLossCanonicalVersionWithoutVersionParameter",
		"TestKnownLossRevIncludeTowardAContainedChild", "TestKnownLossRevIncludeFromContainedMatchSkipsTheContainer", "make mutations",
	},
	"014-contenidos-historia-y-fragmentos.md": {
		"TestSpecHierarchyContainedIntermediate", "TestSpecHierarchyRepeatedContainedIDsAcrossContainers", "TestSpecHierarchySiblingContainedEdgesDoNotReach",
		"TestSpecHierarchyContainedCyclesTerminate", "TestSpecHierarchyOldResultWithContainedIsIndeterminate", "TestSpecHierarchyContainedEdgeToItsContainer",
		"TestSpecHierarchyContainedOnlyPathsNeedNoResources", "TestSpecHierarchySameContainedIDInTheSameLevel",
		"TestSpecHierarchySameIDInDifferentTypes", "TestSpecHierarchyDoesNotMixHierarchyParameters", "TestSpecHierarchyExactDepthAndNodeLimits",
		"TestSpecHierarchyBelowVersionedFindsHistoricalDescendants", "TestSpecHierarchyCurrentRoomHistoricalWardSite",
		"TestSpecHierarchyVersionedQueryFollowsOnlyMatchingEdges", "TestSpecHierarchyVersionedQueryRespectsTheEntryVersion",
		"TestSpecHierarchyAboveVersionedMissingParentIsExcluded",
		"TestSpecHierarchyBelowAndAbove", "TestSpecHierarchyAboveVersionedFallbackIsIndeterminate", "TestSpecHierarchyMissingEvidence",
		"TestSpecHierarchyIncompleteIndexIsIndeterminate", "TestSpecHierarchyIncompleteReferrers",
		"TestSpecHierarchyUpwardWalkUsesOnlyGetAndMemoizes", "TestHierarchyUpwardBudget",
		"TestFHIRNamesOnlyInADR001", "make mutations",
		"TestSpecFragmentReferenceMatch", "TestSpecFragmentTypeModifierIsIDOnly", "TestSpecFragmentChain", "TestSpecFragmentInclude",
		"TestSpecFragmentHierarchy", "TestSpecFragmentHierarchyMultiTarget", "TestSpecFragmentHierarchyChildTypeDecides", "TestSpecFragmentQualifiedFromContainedIsInvalid", "TestSpecFragmentQualifiedChainFromContainedToItsContainer", "TestSpecFragmentIncludeQualifiedFromContainedToItsContainer",
		"TestSpecFragmentSortKey", "TestSpecFragmentOldAndNewResults",
		"TestSpecChainReferenceToAnotherResourcesContained", "TestSpecIncludeReferenceToAnotherContainersContained",
		"TestKnownLossRevIncludeTowardAContainedChild", "TestSpecMemoryResourcesReferencingSkipsFragmentEntries", "TestChainOracle", "TestIncludeOracle", "make check-packages", "make mutations",
		"TestSpecRevIncludeCanonicalFragmentFromAnotherTypeContainer", "TestSpecRevIncludeCanonicalFragmentEdgeWithoutFragment",
		"TestSpecRevIncludeCanonicalFragmentEdgeIsVerifiedAgainstTheNamedResource", "TestSpecRevIncludeCanonicalFragmentKeepsCommonReferences",
		"TestSpecRevIncludeCanonicalFragmentParseGates", "TestSpecRevIncludeCanonicalFragmentNeedsACanonicalPage", "TestSpecRevIncludeCanonicalFragmentNeedsTheContainedIndex",
		"TestIncludeOracle", "make check-packages", "TestSpecCanonicalVersionParameterGap", "make check-packages", "make mutations",
		"TestSpecFragmentHierarchyRootType", "TestSpecFragmentHierarchyMemoKeepsContainerType", "TestSpecHierarchyContainerIsTheJudgedVersion",
		"TestSpecFragmentQualifiedSiblingFromContained", "TestSpecHierarchyDanglingParentIsNotThePinnedVersion", "TestSpecFragmentHierarchyFallbackContainerIsIndeterminate",
		"TestSpecRevIncludeCanonicalFragmentUnverifiedEdgesAreNotAdmitted", "TestSpecHierarchyNodeBudgetBeforeBatch", "TestSpecFragmentExternalLiteral",
		"TestSpecRevIncludeCanonicalFragmentWithoutCanonicalsIsNoted", "TestChainOracle", "TestIncludeOracle", "make mutations",
		"TestSpecHierarchyAboveHashIsTheJudgedVersion", "TestSpecHierarchyHashWithoutIdentityIsIndeterminate", "TestSpecFragmentHierarchySiblingIsAMember",
		"TestSpecFragmentHierarchyPinnedMissingContainerIsIndeterminate", "TestSpecFragmentExternalLiteralWithHistoryAndBelow", "TestSpecFragmentHierarchyReadsAContainerOnce",
		"TestSpecHierarchyContainerIsTheJudgedVersion", "make mutations",
		"TestSpecHierarchyAboveHashEqualityNeedsNoResources", "TestSpecHierarchyHashWithoutIdentityProvesAnotherType",
		"TestSpecFragmentHierarchySiblingIsAMember", "TestSpecFragmentHierarchyPinnedMissingContainerIsIndeterminate", "make mutations",
	},
}

func TestADRsHaveVerification(t *testing.T) {
	rep, err := checkADRs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rep.Problems {
		t.Error(p)
	}
	// El conjunto de ADR y sus citas son los escritos a mano arriba: un ADR
	// nuevo, o una cita nueva, obliga a actualizar esta lista.
	for name, want := range wantADRCitations {
		got, ok := rep.Citations[name]
		if !ok {
			t.Errorf("%s: no citations extracted (is the ADR missing?)", name)
			continue
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: citations\n got %q\nwant %q", name, got, want)
		}
	}
	for name := range rep.Citations {
		if _, ok := wantADRCitations[name]; !ok {
			t.Errorf("%s: ADR without a hand-written citation list in wantADRCitations", name)
		}
	}
}

const (
	adrHead = "# ADR-001 — x\n\n**Estado:** Aceptado\n\n"
	// Los casos escriben el acento grave como «·» para que quepan en cadenas
	// crudas de Go.
	baseTests = "package p\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n\nfunc TestFooBar(t *testing.T) {}\n\nfunc FuzzBar(f *testing.F) {}\n"
	baseMake  = "hl7:\n\ttrue\n"
)

var tick = strings.NewReplacer("·", "`")

// adrCase es un ADR sintético con el repo mínimo que lo rodea. Sus valores
// esperados salen de las reglas del plan 007 §2, no de correr el código.
type adrCase struct {
	name     string
	adr      string            // lo que sigue a adrHead; con raw, el archivo entero
	raw      bool              // adr es el archivo completo
	crlf     bool              // el ADR y el Makefile con finales CRLF
	files    map[string]string // sobre los archivos base (a_test.go, Makefile)
	problems int               // problemas esperados, exactos
	mention  string            // subcadena que debe estar en algún problema
	cites    []string          // citas extraídas esperadas
}

func runADRCase(t *testing.T, c adrCase) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{"a_test.go": baseTests, "Makefile": baseMake}
	for k, v := range c.files {
		files[k] = v
	}
	body := adrHead + c.adr
	if c.raw {
		body = c.adr
	}
	files[filepath.Join("docs", "adr", "001-x.md")] = body
	for p, content := range files {
		content = tick.Replace(content)
		if c.crlf && (strings.HasSuffix(p, ".md") || p == "Makefile") {
			content = strings.ReplaceAll(content, "\n", "\r\n")
		}
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := checkADRs(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) != c.problems {
		t.Errorf("problems = %d, want %d: %q", len(rep.Problems), c.problems, rep.Problems)
	}
	if c.mention != "" && !slices.ContainsFunc(rep.Problems, func(p string) bool { return strings.Contains(p, c.mention) }) {
		t.Errorf("no problem mentions %q: %q", c.mention, rep.Problems)
	}
	if got := rep.Citations["001-x.md"]; !slices.Equal(got, c.cites) {
		t.Errorf("citations = %q, want %q", got, c.cites)
	}
}

func runADRCases(t *testing.T, cases []adrCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { runADRCase(t, c) })
	}
}

// Sección «Verificación»: la gramática Markdown chica del plan 007 §2.1.
func TestADRVerificationSection(t *testing.T) {
	runADRCases(t, []adrCase{
		{name: "named only after the section", adr: "## Verificación\n\nNada aquí.\n\n## Consecuencias\n\n·TestFoo·\n", problems: 1},
		{name: "missing heading", adr: "## Contexto\n\n·TestFoo·\n", problems: 1},
		{name: "repeated heading", adr: "## Verificación\n\n·TestFoo·\n\n## Verificación\n\n·FuzzBar·\n", problems: 1},
		{name: "heading with extra words", adr: "## Verificación falsa\n\n·TestFoo·\n", problems: 1},
		{name: "level three is not the section", adr: "### Verificación\n\n·TestFoo·\n", problems: 1},
		{name: "no space after hashes", adr: "##Verificación\n\n·TestFoo·\n", problems: 1},
		{name: "heading inside a fence", adr: "···\n## Verificación\n·TestFoo·\n···\n\n## Consecuencias\n\n·TestFoo·\n", problems: 1},
		{name: "closing hashes", adr: "## Verificación ##\n\n·TestFoo·\n", cites: []string{"TestFoo"}},
		{name: "closing hashes and spaces", adr: "##   Verificación  ###  \n\n·TestFoo·\n", cites: []string{"TestFoo"}},
		{name: "backtick fence hides a heading", adr: "## Verificación\n\n·TestFoo·\n\n···\n## Consecuencias\n···\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "tilde fence hides a heading", adr: "## Verificación\n\n·TestFoo·\n\n~~~\n## Consecuencias\n~~~\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "shorter tilde line does not close", adr: "## Verificación\n\n·TestFoo·\n\n~~~~\n~~~\n## Consecuencias\n~~~~\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "tildes do not close backticks", adr: "## Verificación\n\n·TestFoo·\n\n···\n~~~\n## Consecuencias\n···\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "backticks do not close tildes", adr: "## Verificación\n\n·TestFoo·\n\n~~~\n···\n## Consecuencias\n~~~\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "longer line closes the fence", adr: "## Verificación\n\n·FuzzBar·\n\n···\nx\n····\n\n·TestFoo·\n\n## Consecuencias\n\n·TestFooBar·\n", cites: []string{"FuzzBar", "TestFoo"}},
		{name: "shorter line does not close the fence", adr: "## Verificación\n\n·TestFoo·\n\n····\n···\n## Consecuencias\n····\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "four spaces open no fence", adr: "## Verificación\n\n·TestFoo·\n\n    ···\n## Consecuencias\n\n·FuzzBar·\n", cites: []string{"TestFoo"}},
		{name: "four spaces close no fence", adr: "## Verificación\n\n·TestFoo·\n\n···\n    ···\n## Consecuencias\n···\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "four spaces make no heading", adr: "## Verificación\n\n·TestFoo·\n\n    ## Consecuencias\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "three spaces still open a fence", adr: "## Verificación\n\n·TestFoo·\n\n   ···\n## Consecuencias\n   ···\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "setext dashes", adr: "## Verificación\n\n·TestFoo·\n\nConsecuencias\n--------------\n\n·FuzzBar·\n", problems: 1},
		{name: "setext equals", adr: "## Verificación\n\n·TestFoo·\n\nConsecuencias\n==============\n\n·FuzzBar·\n", problems: 1},
		{name: "thematic break is not setext", adr: "## Verificación\n\n·TestFoo·\n\n---\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "dashes inside a fence are not setext", adr: "## Verificación\n\n·TestFoo·\n\n···\ntexto\n---\n···\n", cites: []string{"TestFoo"}},
		{name: "crlf", crlf: true, adr: "## Contexto\n\nx\n\n## Verificación\n\n·FuzzBar·\n\n## Consecuencias\n\n·TestFoo·\n", cites: []string{"FuzzBar"}},
		{name: "setext with crlf", crlf: true, adr: "## Verificación\n\n·TestFoo·\n\nConsecuencias\n--------------\n\n·FuzzBar·\n", problems: 1},
		{name: "level one ends the section", adr: "## Verificación\n\n·TestFoo·\n\n# Otro\n\n·FuzzBar·\n", cites: []string{"TestFoo"}},
		{name: "level three does not end the section", adr: "## Verificación\n\n·TestFoo·\n\n### Sub\n\n·FuzzBar·\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "missing status", raw: true, adr: "# ADR\n\n## Verificación\n\n·TestFoo·\n", problems: 1, cites: []string{"TestFoo"}},
	})
}

// Citas: solo fragmentos de código completos (plan 007 §2.2).
func TestADRVerificationCitations(t *testing.T) {
	const sec = "## Verificación\n\n"
	onlyFooBar := map[string]string{"a_test.go": "package p\n\nimport \"testing\"\n\nfunc TestFooBar(t *testing.T) {}\n"}
	runADRCases(t, []adrCase{
		{name: "subtest path", adr: sec + "·TestFoo/sub· y ·TestFoo·\n", problems: 1, cites: []string{"TestFoo"}},
		{name: "bare name in prose", adr: sec + "TestFoo en prosa, ·FuzzBar·.\n", cites: []string{"FuzzBar"}},
		{name: "benchmark and example", adr: sec + "·BenchmarkX· ·ExampleX· ·TestFoo·\n", problems: 2, cites: []string{"TestFoo"}},
		{name: "malformed spans", adr: sec + "·TestFoo bar· ·TestFoo**· ·TestFoo*bar· ·Test-Foo· ·FuzzBar·\n", problems: 4, cites: []string{"FuzzBar"}},
		{name: "exact name needs the exact function", adr: sec + "·TestFoo·\n", files: onlyFooBar, problems: 1, cites: []string{"TestFoo"}},
		{name: "family with a match", adr: sec + "·TestFooB*·\n", cites: []string{"TestFooB*"}},
		{name: "family without a match", adr: sec + "·TestNope*·\n", problems: 1, cites: []string{"TestNope*"}},
		{name: "test family does not match fuzz", adr: sec + "·TestBar*·\n", problems: 1, cites: []string{"TestBar*"}},
		{name: "fuzz family", adr: sec + "·FuzzB*·\n", cites: []string{"FuzzB*"}},
		{name: "double backticks", adr: sec + "··TestFoo·· y ·· FuzzBar ··\n", cites: []string{"TestFoo", "FuzzBar"}},
		{name: "fenced block is not counted", adr: sec + "·FuzzBar·\n\n···\n·TestGhost·\nTestFoo\n···\n", cites: []string{"FuzzBar"}},
		{name: "repeated citations are kept", adr: sec + "·TestFoo· y ·TestFoo·\n", cites: []string{"TestFoo", "TestFoo"}},
		{name: "section with no citation", adr: sec + "Solo prosa con TestFoo.\n", problems: 1},
	})
}

// Inventario: lo que Go corre (plan 007 §2.3).
func TestADRVerificationInventory(t *testing.T) {
	const imp = "import \"testing\"\n\n"
	ghost := func(tag, body string) string {
		if tag != "" {
			tag = "//go:build " + tag + "\n\n"
		}
		return tag + "package p\n\n" + imp + body
	}
	const fn = "func TestGhost(t *testing.T) {}\n"
	// Un test que solo existe con el tag hl7 no existe para el inventario, sea
	// cual sea el Makefile (plan 007 §7.9).
	hl7File := map[string]string{"g_test.go": ghost("hl7", fn)}
	cases := []struct {
		name     string
		files    map[string]string
		cite     string
		problems int
		mk       string // Makefile; por defecto el base
		mention  string
	}{
		{name: "testdata", files: map[string]string{"testdata/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "nested testdata", files: map[string]string{"sub/testdata/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "vendor", files: map[string]string{"vendor/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "underscore dir", files: map[string]string{"_x/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "dot dir", files: map[string]string{".hid/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "tag that is not run", files: map[string]string{"g_test.go": ghost("integration", fn)}, cite: "TestGhost", problems: 1},
		{name: "ignore tag", files: map[string]string{"g_test.go": ghost("ignore", fn)}, cite: "TestGhost", problems: 1},
		{name: "both tags needed", files: map[string]string{"g_test.go": ghost("hl7 && integration", fn)}, cite: "TestGhost", problems: 1},
		{name: "hl7 only does not exist", files: hl7File, cite: "TestGhost", problems: 1, mention: "not a function that go test runs"},
		{name: "hl7 only, whatever the Makefile runs", files: hl7File, cite: "TestGhost", problems: 1, mk: "check-hl7:\n\tgo test -tags hl7 .\n"},
		{name: "hl7 only fuzz", files: map[string]string{"g_test.go": ghost("hl7", "func FuzzGhost(f *testing.F) {}\n")}, cite: "FuzzGhost", problems: 1},
		{name: "nested module", files: map[string]string{"nested/go.mod": "module n\n", "nested/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "root go.mod does not skip the root", files: map[string]string{"go.mod": "module r\n", "g_test.go": ghost("", fn)}, cite: "TestGhost"},
		{name: "deep nested module", files: map[string]string{"a/b/go.mod": "module n\n", "a/b/c/g_test.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "import alias", files: map[string]string{"g_test.go": "package p\n\nimport tt \"testing\"\n\nfunc TestGhost(t *tt.T) {}\n"}, cite: "TestGhost"},
		{name: "import alias fuzz", files: map[string]string{"g_test.go": "package p\n\nimport tt \"testing\"\n\nfunc FuzzGhost(f *tt.F) {}\n"}, cite: "FuzzGhost"},
		{name: "alias hides the plain name", files: map[string]string{"g_test.go": "package p\n\nimport tt \"testing\"\n\nfunc TestGhost(t *testing.T) {}\n"}, cite: "TestGhost", problems: 1},
		{name: "another package named testing", files: map[string]string{"g_test.go": "package p\n\nimport \"other/testing\"\n\nfunc TestGhost(t *testing.T) {}\n"}, cite: "TestGhost", problems: 1},
		{name: "raw string import", files: map[string]string{"g_test.go": "package p\n\nimport `testing`\n\nfunc TestGhost(t *testing.T) {}\n"}, cite: "TestGhost"},
		{name: "raw string import with an alias", files: map[string]string{"g_test.go": "package p\n\nimport tt `testing`\n\nfunc TestGhost(t *tt.T) {}\n"}, cite: "TestGhost"},
		{name: "escaped import path", files: map[string]string{"g_test.go": "package p\n\nimport \"\\x74esting\"\n\nfunc TestGhost(t *testing.T) {}\n"}, cite: "TestGhost"},
		{name: "raw string dot import", files: map[string]string{"g_test.go": "package p\n\nimport . `testing`\n\nfunc TestGhost(t *T) {}\n"}, cite: "TestGhost", problems: 2, mention: "unsupported"},
		{name: "dot import of testing", files: map[string]string{"g_test.go": "package p\n\nimport . \"testing\"\n\nfunc TestGhost(t *T) {}\n"}, cite: "TestGhost", problems: 2, mention: "unsupported"},
		{name: "blank import of testing", files: map[string]string{"g_test.go": "package p\n\nimport _ \"testing\"\n\nfunc TestGhost(t *testing.T) {}\n"}, cite: "TestGhost", problems: 2, mention: "unsupported"},
		{name: "result", files: map[string]string{"g_test.go": ghost("", "func TestGhost(t *testing.T) int { return 0 }\n")}, cite: "TestGhost", problems: 1},
		{name: "error result", files: map[string]string{"g_test.go": ghost("", "func TestGhost(t *testing.T) error { return nil }\n")}, cite: "TestGhost", problems: 1},
		{name: "fuzz with a result", files: map[string]string{"g_test.go": ghost("", "func FuzzGhost(f *testing.F) bool { return true }\n")}, cite: "FuzzGhost", problems: 1},
		{name: "not hl7 is run by default", files: map[string]string{"g_test.go": ghost("!hl7", fn)}, cite: "TestGhost"},
		{name: "deep directory", files: map[string]string{"sub/deep/g_test.go": ghost("", fn)}, cite: "TestGhost"},
		{name: "external test package", files: map[string]string{"g_test.go": "package p_test\n\n" + imp + fn}, cite: "TestGhost"},
		{name: "not a test file", files: map[string]string{"g.go": ghost("", fn)}, cite: "TestGhost", problems: 1},
		{name: "testing.B parameter", files: map[string]string{"g_test.go": ghost("", "func TestGhost(t *testing.B) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "receiver", files: map[string]string{"g_test.go": ghost("", "type S struct{}\n\nfunc (S) TestGhost(t *testing.T) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "type parameters", files: map[string]string{"g_test.go": ghost("", "func TestGhost[T any](t *testing.T) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "no parameters", files: map[string]string{"g_test.go": ghost("", "func TestGhost() {}\n")}, cite: "TestGhost", problems: 1},
		{name: "two parameters", files: map[string]string{"g_test.go": ghost("", "func TestGhost(t *testing.T, n int) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "two names in one parameter", files: map[string]string{"g_test.go": ghost("", "func TestGhost(a, b *testing.T) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "unnamed parameter", files: map[string]string{"g_test.go": ghost("", "func TestGhost(*testing.T) {}\n")}, cite: "TestGhost"},
		{name: "fuzz with testing.F", files: map[string]string{"g_test.go": ghost("", "func FuzzGhost(f *testing.F) {}\n")}, cite: "FuzzGhost"},
		{name: "fuzz with testing.T", files: map[string]string{"g_test.go": ghost("", "func FuzzGhost(t *testing.T) {}\n")}, cite: "FuzzGhost", problems: 1},
		{name: "test with testing.F", files: map[string]string{"g_test.go": ghost("", "func TestGhost(f *testing.F) {}\n")}, cite: "TestGhost", problems: 1},
		{name: "lowercase after the prefix", files: map[string]string{"g_test.go": ghost("", "func Testghost(t *testing.T) {}\n")}, cite: "Testghost", problems: 1},
		{name: "family in a tagged file", files: hl7File, cite: "TestGho*", problems: 1},
		{name: "family in testdata", files: map[string]string{"testdata/g_test.go": ghost("", fn)}, cite: "TestGho*", problems: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{}
			for k, v := range c.files {
				files[k] = v
			}
			if c.mk != "" {
				files["Makefile"] = c.mk
			}
			runADRCase(t, adrCase{
				crlf: strings.HasSuffix(c.name, "crlf"),
				adr:  "## Verificación\n\n·" + c.cite + "·\n", files: files,
				problems: c.problems, mention: c.mention, cites: []string{c.cite},
			})
		})
	}
}

// Targets: solo reglas literales e incondicionales (plan 007 §2.4).
func TestADRVerificationTargets(t *testing.T) {
	cite := func(target string) string { return "## Verificación\n\n·make " + target + "·\n" }
	mk := func(s string) map[string]string { return map[string]string{"Makefile": s} }
	cases := []struct {
		name     string
		target   string
		files    map[string]string
		problems int
		mention  string
	}{
		{"single colon", "hl7", mk("hl7:\n\ttrue\n"), 0, ""},
		{"double colon", "hl7", mk("hl7::\n\ttrue\n"), 0, ""},
		{"dot and underscore", "a_b.c-d9", mk("a_b.c-d9:\n\ttrue\n"), 0, ""},
		{"with prerequisites", "hl7", mk("hl7: other\n\ttrue\n"), 0, ""},
		{"among several targets", "hl7", mk("a hl7: dep\n\ttrue\n"), 0, ""},
		{"crlf", "hl7", mk("hl7:\n\ttrue\n"), 0, ""},
		{"no rule", "hl7", mk("other:\n\ttrue\n"), 1, "unsupported"},
		{"no makefile content", "hl7", mk(""), 1, "unsupported"},
		{"only .PHONY", "hl7", mk(".PHONY: hl7\n"), 1, "unsupported"},
		{"inside a recipe", "hl7", mk("all:\n\thl7: x\n"), 1, "unsupported"},
		{"inside define", "hl7", mk("define X\nhl7:\n\ttrue\nendef\n"), 1, "unsupported"},
		{"inside ifeq", "hl7", mk("ifeq (a,b)\nhl7:\n\ttrue\nendif\n"), 1, "unsupported"},
		{"inside ifneq else", "hl7", mk("ifneq (a,b)\nx:\nelse\nhl7:\n\ttrue\nendif\n"), 1, "unsupported"},
		{"inside ifdef", "hl7", mk("ifdef X\nhl7:\n\ttrue\nendif\n"), 1, "unsupported"},
		{"inside ifndef", "hl7", mk("ifndef X\nhl7:\n\ttrue\nendif\n"), 1, "unsupported"},
		{"inside nested conditionals", "hl7", mk("ifdef A\nifdef B\nx:\nendif\nhl7:\nendif\n"), 1, "unsupported"},
		{"after a conditional", "hl7", mk("ifdef X\nx:\nendif\nhl7:\n\ttrue\n"), 0, ""},
		{"after a define", "hl7", mk("define X\nx:\nendef\nhl7:\n\ttrue\n"), 0, ""},
		{"assignment is not a rule", "hl7", mk("hl7 := 1\n"), 1, "unsupported"},
		{"phony target itself", ".PHONY", mk(".PHONY: hl7\n"), 1, "unsupported"},
		{"triple colon assignment", "hl7", mk("hl7 :::= 1\n"), 1, "unsupported"},
		{"continued line", "hl7", mk("X = a \\\nhl7: b\n"), 1, "unsupported"},
		{"continued line crlf", "hl7", mk("X = a \\\nhl7: b\n"), 1, "unsupported"},
		{"through include", "hl7", map[string]string{"Makefile": "include other.mk\n", "other.mk": "hl7:\n\ttrue\n"}, 1, "unsupported"},
		{"through a pattern", "a.x", mk("%.x: %.y\n\ttrue\n"), 1, "unsupported"},
		{"through a variable", "hl7", mk("T := hl7\n$(T):\n\ttrue\n"), 1, "unsupported"},
		{"commented rule", "hl7", mk("# hl7:\n"), 1, "unsupported"},
		{"target-specific variable", "hl7", mk("hl7: MODE = verify\n"), 1, "unsupported"},
		{"target-specific colon equals", "hl7", mk("hl7: MODE := verify\n"), 1, "unsupported"},
		{"target-specific double colon equals", "hl7", mk("hl7: MODE ::= verify\n"), 1, "unsupported"},
		{"target-specific conditional equals", "hl7", mk("hl7: MODE ?= verify\n"), 1, "unsupported"},
		{"target-specific append", "hl7", mk("hl7: MODE += verify\n"), 1, "unsupported"},
		{"target-specific shell assignment", "hl7", mk("hl7: MODE != echo verify\n"), 1, "unsupported"},
		{"target-specific variable, no spaces", "hl7", mk("hl7:MODE=verify\n"), 1, "unsupported"},
		{"variable on a double colon", "hl7", mk("hl7:: MODE = verify\n"), 1, "unsupported"},
		{"comment after the colon is still a rule", "hl7", mk("hl7: # mode=verify\n\ttrue\n"), 0, ""},
		{"comment after a prerequisite", "hl7", mk("hl7: dep # a=b\n\ttrue\n"), 0, ""},
		{"comment after a double colon", "hl7", mk("hl7:: # a=b\n\ttrue\n"), 0, ""},
		{"comment after the target", "hl7", mk("hl7 # a:b\n"), 1, "unsupported"},
		{"assignment with a comment", "hl7", mk("hl7 := 1 # c\n"), 1, "unsupported"},
		{"target variable with a comment", "hl7", mk("hl7: MODE = verify # c\n"), 1, "unsupported"},
		{"comment inside a conditional header", "hl7", mk("ifdef X # c\nhl7:\nendif\n"), 1, "unsupported"},
		{"endif with a comment closes the conditional", "hl7", mk("ifdef X\nx:\nendif # c\nhl7:\n"), 0, ""},
		{"escaped hash in a rule line", "hl7", mk("hl7: a\\#b\n"), 1, "unsupported"},
		{"escaped hash in a target name", "hl7", mk("a\\#b hl7:\n"), 1, "unsupported"},
		{"escaped hash in a variable", "hl7", mk("X = a\\#b\nhl7:\n"), 0, ""},
		{"option-like target with a literal rule", "-n", mk("-n:\n\ttrue\n"), 1, "option"},
		{"dash target with a literal rule", "-", mk("-:\n"), 1, "option"},
		{"dash inside a name is fine", "a-n", mk("a-n:\n"), 0, ""},
		{"rule with a dependency", "hl7", mk("hl7: dep\n"), 0, ""},
		{"rule with a one-line recipe", "hl7", mk("hl7: dep; echo a=b\n"), 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runADRCase(t, adrCase{
				adr: cite(c.target), files: c.files, crlf: strings.HasSuffix(c.name, "crlf"),
				problems: c.problems, mention: c.mention, cites: []string{"make " + c.target},
			})
		})
	}
}
