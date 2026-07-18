package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestParseAListPreMediaRootFlag(t *testing.T) {
	got := parseAListPreMediaRootFlag(" 進撃の巨人 第四季 , video/incoming/115/ja ; / ")
	want := []string{"進撃の巨人 第四季", "video/incoming/115/ja"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("roots=%v want %v", got, want)
	}
}

func TestMediaSchedulersRunIndependently(t *testing.T) {
	originalPreMedia := runScheduledPreMediaProcess
	originalVideoSync := runScheduledVideoSync
	t.Cleanup(func() {
		runScheduledPreMediaProcess = originalPreMedia
		runScheduledVideoSync = originalVideoSync
	})

	calls := []string{}
	runScheduledPreMediaProcess = func() error {
		calls = append(calls, "premedia")
		return errors.New("premedia failed")
	}
	runScheduledVideoSync = func(trigger string, clientState map[string]string, sourceURLScope []string) error {
		calls = append(calls, "youtube:"+trigger)
		if clientState != nil {
			t.Fatalf("clientState=%v, want nil for scheduled sync", clientState)
		}
		if sourceURLScope != nil {
			t.Fatalf("sourceURLScope=%v, want nil for scheduled sync", sourceURLScope)
		}
		return nil
	}

	runPreMediaSchedulerCycle("premedia_trigger")
	if want := []string{"premedia"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("after premedia cycle calls=%v want %v", calls, want)
	}

	runYouTubeSubscriptionSchedulerCycle("youtube_trigger")
	want := []string{"premedia", "youtube:youtube_trigger"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("after youtube cycle calls=%v want %v", calls, want)
	}
}

func TestVideoJobRecoveryAndYouTubeRepairSchedulersAreIndependent(t *testing.T) {
	originalRecovery := runScheduledVideoJobRecovery
	originalRepair := runScheduledYouTubeMetadataRepair
	t.Cleanup(func() {
		runScheduledVideoJobRecovery = originalRecovery
		runScheduledYouTubeMetadataRepair = originalRepair
	})

	calls := []string{}
	runScheduledVideoJobRecovery = func(ctx context.Context) error {
		calls = append(calls, "recovery")
		return errors.New("recovery failed")
	}
	runScheduledYouTubeMetadataRepair = func(ctx context.Context) (weakYouTubeMetadataRepairSummary, error) {
		calls = append(calls, "repair")
		return weakYouTubeMetadataRepairSummary{Total: 1, Updated: 1}, nil
	}

	runVideoJobRecoverySchedulerCycle("recovery_trigger")
	if want := []string{"recovery"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("after recovery cycle calls=%v want %v", calls, want)
	}

	runYouTubeMetadataRepairSchedulerCycle("repair_trigger")
	want := []string{"recovery", "repair"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("after repair cycle calls=%v want %v", calls, want)
	}
}
