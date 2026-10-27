package main

import (
	"testing"

	"github.com/akrck02/bubble"
)

// newTestScreen is a chat with both looks, as main makes it.
func newTestScreen(test *testing.T) *screen {
	test.Helper()
	light, err := chatLook(bubble.ModeLight)
	if err != nil {
		test.Fatal(err)
	}
	dark, err := chatLook(bubble.ModeDark)
	if err != nil {
		test.Fatal(err)
	}
	return &screen{light: light, dark: dark}
}

// A person whose system is light sees a light chat, and a dark one when the system turns dark.
func TestTheChatTakesTheSystemsTheme(test *testing.T) {
	chat := newTestScreen(test)
	chat.setDark(false)
	if mode := chat.currentLook().design.Options.Mode; mode != bubble.ModeLight {
		test.Fatalf("with a light system the chat is %s", mode)
	}
	chat.setDark(true)
	if mode := chat.currentLook().design.Options.Mode; mode != bubble.ModeDark {
		test.Fatalf("with a dark system the chat is %s", mode)
	}
}

// The ground is kept between frames, so a change of theme must paint it again: otherwise a light
// chat would sit on the dark ground until the page changed size.
func TestTheGroundIsPaintedAgainWhenTheThemeChanges(test *testing.T) {
	chat := newTestScreen(test)
	chat.setDark(true)
	darkGround := chat.groundFor(40, 30)
	chat.setDark(false)
	lightGround := chat.groundFor(40, 30)
	if lightGround == darkGround {
		test.Fatal("the ground was not painted again for the light theme")
	}
	if chat.groundFor(40, 30) != lightGround {
		test.Fatal("the ground was painted again although nothing changed")
	}
}
