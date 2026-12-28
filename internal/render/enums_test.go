package render

import (
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// EVERY WAY A SEAT MAY USE THE ROOM BELOW ITS CAP OF RUNS MAPS ONTO THE ENGINE'S,
// and unset onto nothing, which the engine reads as fixed.
func TestEveryRunConcurrencyMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for concurrency, want := range map[v1alpha1.RunConcurrency]string{
		v1alpha1.RunConcurrencyFixed: "fixed", v1alpha1.RunConcurrencyAuto: "auto", "": "",
	} {
		if got := runConcurrency(concurrency); got != want {
			t.Errorf("concurrency %q renders %q, want %q", concurrency, got, want)
		}
	}
}

// EVERY GOOGLE CLOUD LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset
// onto nothing, which the engine reads as viewer.
func TestEveryGoogleCloudLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.GoogleCloudLevel]string{
		v1alpha1.GoogleCloudLevelViewer: "viewer", v1alpha1.GoogleCloudLevelOperator: "operator",
		v1alpha1.GoogleCloudLevelAdminister: levelAdminister, "": "",
	} {
		if got := googleCloudLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}

// EVERY ADMOB LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset onto
// nothing, which the engine reads as read.
func TestEveryAdMobLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.AdMobLevel]string{
		v1alpha1.AdMobLevelRead: levelRead, v1alpha1.AdMobLevelOperate: levelOperate,
		v1alpha1.AdMobLevelAdminister: levelAdminister, "": "",
	} {
		if got := adMobLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}

// EVERY ADSENSE LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset onto
// nothing, which the engine reads as read.
func TestEveryAdSenseLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.AdSenseLevel]string{
		v1alpha1.AdSenseLevelRead: levelRead, v1alpha1.AdSenseLevelOperate: levelOperate,
		v1alpha1.AdSenseLevelAdminister: levelAdminister, "": "",
	} {
		if got := adSenseLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}

// EVERY APPLE ADS LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset onto
// nothing, which the engine reads as read.
func TestEveryAppleAdsLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.AppleAdsLevel]string{
		v1alpha1.AppleAdsLevelRead: levelRead, v1alpha1.AppleAdsLevelOperate: levelOperate,
		v1alpha1.AppleAdsLevelAdminister: levelAdminister, "": "",
	} {
		if got := appleAdsLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}

// EVERY META ADS LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset onto
// nothing, which the engine reads as read.
func TestEveryMetaAdsLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.MetaAdsLevel]string{
		v1alpha1.MetaAdsLevelRead: levelRead, v1alpha1.MetaAdsLevelOperate: levelOperate,
		v1alpha1.MetaAdsLevelAdminister: levelAdminister, "": "",
	} {
		if got := metaAdsLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}

// EVERY META ADS IDENTITY A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset
// onto nothing, which the engine reads as company.
func TestEveryMetaAdsIdentityMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for identity, want := range map[v1alpha1.MetaAdsIdentity]string{
		v1alpha1.MetaAdsIdentityOwn: "own", v1alpha1.MetaAdsIdentityCompany: "company", "": "",
	} {
		if got := metaAdsIdentity(identity); got != want {
			t.Errorf("Meta Ads identity %q renders %q, want %q", identity, got, want)
		}
	}
}

// EVERY GOOGLE PLAY LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset
// onto nothing, which the engine reads as read.
func TestEveryGooglePlayLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.GooglePlayLevel]string{
		v1alpha1.GooglePlayLevelRead: levelRead, v1alpha1.GooglePlayLevelOperate: levelOperate,
		v1alpha1.GooglePlayLevelAdminister: levelAdminister, "": "",
	} {
		if got := googlePlayLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}
