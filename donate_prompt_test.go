package main

import (
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestShouldShowDonatePrompt(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	// 1. 未满 10 集不弹
	if shouldShowDonatePrompt(model.DonatePromptState{CompletedEpisodes: 9}, now) {
		t.Fatalf("expected false below 10 episodes")
	}

	// 2. 满 10 集首次弹出
	if !shouldShowDonatePrompt(model.DonatePromptState{CompletedEpisodes: 10}, now) {
		t.Fatalf("expected true at 10 episodes milestone")
	}

	// 3. 7 天「下次再说」冷却期内不弹
	stLaterCooldown := model.DonatePromptState{
		CompletedEpisodes: 35,
		PromptCount:       1,
		LastPromptAt:      now.Add(-5 * 24 * time.Hour).UnixMilli(),
		NextAllowedAt:     now.Add(2 * 24 * time.Hour).UnixMilli(),
	}
	if shouldShowDonatePrompt(stLaterCooldown, now) {
		t.Fatalf("expected false within 7-day later cooldown")
	}

	// 4. 14 天「去支持」冷却期内不弹
	stSupportCooldown := model.DonatePromptState{
		CompletedEpisodes: 65,
		PromptCount:       2,
		LastPromptAt:      now.Add(-10 * 24 * time.Hour).UnixMilli(),
		NextAllowedAt:     now.Add(4 * 24 * time.Hour).UnixMilli(),
	}
	if shouldShowDonatePrompt(stSupportCooldown, now) {
		t.Fatalf("expected false within 14-day support cooldown")
	}

	// 5. 冷却期结束但未到下个里程碑（30 集）不弹
	stLowEp := model.DonatePromptState{
		CompletedEpisodes: 25,
		PromptCount:       1,
		NextAllowedAt:     now.Add(-24 * time.Hour).UnixMilli(),
	}
	if shouldShowDonatePrompt(stLowEp, now) {
		t.Fatalf("expected false before 30-episode second milestone")
	}

	// 6. 冷却期结束且达到 30 集弹出第 2 次
	stSecond := model.DonatePromptState{
		CompletedEpisodes: 30,
		PromptCount:       1,
		NextAllowedAt:     now.Add(-time.Hour).UnixMilli(),
	}
	if !shouldShowDonatePrompt(stSecond, now) {
		t.Fatalf("expected true for second milestone after cooldown")
	}

	// 7. 达到终身 3 次上限后不再弹出
	stMax := model.DonatePromptState{
		CompletedEpisodes: 120,
		PromptCount:       3,
		NextAllowedAt:     now.Add(-90 * 24 * time.Hour).UnixMilli(),
	}
	if shouldShowDonatePrompt(stMax, now) {
		t.Fatalf("expected false after reaching max 3 prompts")
	}
}
