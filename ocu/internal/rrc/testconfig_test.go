package rrc

import (
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

func testTimerConfig(c TimerConfig) TimerConfig {
	if c.T300 <= 0 {
		c.T300 = time.Second
	}
	if c.T301 <= 0 {
		c.T301 = time.Second
	}
	if c.T304 <= 0 {
		c.T304 = time.Second
	}
	if c.T319 <= 0 {
		c.T319 = time.Second
	}
	if c.FSMQueueEntries <= 0 {
		c.FSMQueueEntries = 64
	}
	return c
}

func New() *StandardLayer {
	l, err := NewWithConfig(testTimerConfig(TimerConfig{}), nil)
	if err != nil {
		panic(err)
	}
	return l
}

func newTestUEMachine(ueID uint32, eff effects, cfg TimerConfig, log Logger) *fsm.Machine {
	return newUEMachine(ueID, eff, testTimerConfig(cfg), log)
}
