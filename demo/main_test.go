package main

import (
	"testing"
	"time"
)

func TestChaosHealsByItself(t *testing.T) {
	now := time.Now()
	c := chaos{ErrorRate: 0.5, Until: now.Add(30 * time.Second)}
	if !c.active(now) {
		t.Fatal("fresh chaos should be active")
	}
	if c.active(now.Add(31 * time.Second)) {
		t.Fatal("chaos should heal after its TTL")
	}
	if (chaos{ErrorRate: 0.5}).active(now.Add(time.Hour)) != true {
		t.Fatal("chaos without a TTL should stay")
	}
	if (chaos{}).active(now) {
		t.Fatal("no damage is not active chaos")
	}
}
