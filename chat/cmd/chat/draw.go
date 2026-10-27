package main

import (
	"strconv"
	"strings"

	"github.com/akrck02/bubble/goui"
	"github.com/akrck02/go-renderer/draw2d"
	ui "github.com/akrck02/go-ui"

	"github.com/akrck02/LLM-CP/chat/conversation"
)

// Measures of the chat, in pixels.
const (
	chatListWidth   = 340
	listAvatar      = 44
	messageAvatar   = 34
	bubbleRadius    = 14
	bubbleMaxWidth  = 520
	bubbleShare     = 0.72 // of the page's width, on a narrow screen
	letterWidth     = 9    // about, in pixels: a line of more letters than fit is wrapped
	previewLetters  = 24
	paneGap         = 12
	narrowWidth     = 720 // under this, a phone: one pane at a time
	membersLetters  = 40
	paneRadius      = 18
	setupWidth      = 360
	messagesPadding = 16
	messageGap      = 8
)

// nameColours are the colours sessions get, for their names and pictures: one each, always the same.
var nameColours = []draw2d.Color{
	draw2d.MustHex("#E17076"), draw2d.MustHex("#7BC862"), draw2d.MustHex("#E5CA77"),
	draw2d.MustHex("#65AADD"), draw2d.MustHex("#A695E7"), draw2d.MustHex("#EE7AAE"),
	draw2d.MustHex("#6EC9CB"), draw2d.MustHex("#FAA774"),
}

var white = draw2d.MustHex("#FFFFFF")

func colourOf(name string) draw2d.Color {
	return nameColours[conversation.ColorIndex(name, len(nameColours))]
}

// draw lays out the whole page: glass's ground, and over it the chats on the left and the open
// one beside them, as panes.
func (chat *screen) draw(context *ui.Context) {
	chat.mutex.Lock()
	defer chat.mutex.Unlock()
	context.Theme = chat.currentLook().theme
	width, height := context.Size()
	context.Image(chat.groundFor(int(width), int(height)), ui.Layout{Width: ui.Grow(), Height: ui.Grow()}, 0)
	narrow := width < narrowWidth
	chat.bubbleWidth = min(bubbleMaxWidth, width*bubbleShare)
	context.Overlay("screen", ui.LayerOptions{Width: ui.Fixed(width), Height: ui.Fixed(height)}, func() {
		insets := context.Insets() // a phone's status and gesture bars; zero in a browser
		clear := ui.Padding{Top: insets.Top + paneGap, Bottom: insets.Bottom + paneGap, Left: insets.Left + paneGap, Right: insets.Right + paneGap}
		context.Box(ui.Layout{Width: ui.Grow(), Height: ui.Grow(), Padding: clear, Gap: paneGap}, func() {
			if chat.drawSetup(context) {
				return
			}
			switch {
			case !narrow:
				chat.chatList(context, ui.Fixed(chatListWidth))
				chat.openChat(context, false)
			case chat.showingList || chat.open == "":
				chat.chatList(context, ui.Grow())
			default:
				chat.openChat(context, true)
			}
		})
	})
	chat.afterFrame(narrow)
}

// groundFor is glass's ground at the page's size, painted again only when the size or the
// system's theme changes.
func (chat *screen) groundFor(width, height int) *draw2d.Image {
	size := [2]int{max(width, 1), max(height, 1)}
	if chat.ground == nil || size != chat.groundSize || chat.isDark != chat.groundIsDark {
		chat.ground = draw2d.NewImage(goui.Ground(chat.currentLook().design, size[0], size[1]))
		chat.groundSize, chat.groundIsDark = size, chat.isDark
	}
	return chat.ground
}

// chatList is the column of chats, newest first, each with its last message and what is unread.
func (chat *screen) chatList(context *ui.Context, width ui.Sizing) {
	theme := context.Theme
	pane := ui.Look{Fill: theme.Surface, Radius: paneRadius, Clip: true}
	context.Frame(ui.Layout{Direction: ui.Vertical, Width: width, Height: ui.Grow()}, pane, func() {
		context.Box(ui.Layout{Width: ui.Grow(), Padding: ui.PadXY(16, 14), Gap: 10, AlignY: ui.Center}, func() {
			context.Text("LLM-CP", ui.TextStyle{Size: theme.HeadingSize, Weight: draw2d.Bold})
			context.Spacer()
			status, colour := "connecting…", theme.InkSoft
			if chat.online {
				status, colour = "live", theme.Primary
			}
			context.Text(status, ui.TextStyle{Size: theme.SmallTextSize, Color: colour, Weight: draw2d.Bold})
		})
		context.ScrollArea("chats", ui.Layout{Width: ui.Grow(), Height: ui.Grow(), Padding: ui.Pad(6), Gap: 2}, func() {
			for _, each := range chat.log.Chats() {
				if chat.chatRow(context, each) {
					chat.open, chat.showingList = each.Topic, false
				}
			}
		})
	})
}

// chatRow is one chat in the list; it tells whether it was clicked.
func (chat *screen) chatRow(context *ui.Context, row *conversation.Chat) bool {
	theme := context.Theme
	look := ui.Look{Radius: theme.ControlRadius}
	hovered := look
	hovered.Fill = theme.Sunken
	if row.Topic == chat.open {
		look.Fill, hovered.Fill = theme.PrimaryTint, theme.PrimaryTint
	}
	look.Clip, hovered.Clip = true, true // a long name or preview is cut at the list's edge
	layout := ui.Layout{Width: ui.Grow(), Padding: ui.PadXY(10, 8), Gap: 12, AlignY: ui.Center}
	return context.Clickable("chat "+row.Topic, layout, ui.Looks{Normal: look, Hovered: hovered, Pressed: hovered}, func() {
		avatar(context, row.Topic, listAvatar)
		context.Box(ui.Layout{Direction: ui.Vertical, Width: ui.Grow(), Gap: 4}, func() {
			last := row.Last()
			context.Box(ui.Layout{Width: ui.Grow(), AlignY: ui.Center}, func() {
				context.Text(row.Topic, ui.TextStyle{Weight: draw2d.Bold})
				context.Spacer()
				context.Text(last.Published.Format("15:04"), ui.TextStyle{Size: theme.SmallTextSize, Color: theme.InkSoft})
			})
			context.Box(ui.Layout{Width: ui.Grow(), AlignY: ui.Center, Gap: 6}, func() {
				context.Text(last.From+":", ui.TextStyle{Color: colourOf(last.From)})
				context.Text(shortened(last.Text, previewLetters), ui.TextStyle{Color: theme.InkSoft})
				context.Spacer()
				if row.Unread > 0 && row.Topic != chat.open {
					unreadBadge(context, row.Unread)
				}
			})
		})
	})
}

// openChat is the open chat: its header, and its messages over a sunken ground, newest at the bottom.
func (chat *screen) openChat(context *ui.Context, narrow bool) {
	theme := context.Theme
	open := chat.log.Open(chat.open)
	pane := ui.Look{Fill: theme.Surface, Radius: paneRadius, Clip: true}
	context.Frame(ui.Layout{Direction: ui.Vertical, Width: ui.Grow(), Height: ui.Grow()}, pane, func() {
		if open == nil {
			context.Box(ui.Layout{Width: ui.Grow(), Height: ui.Grow(), AlignX: ui.Center, AlignY: ui.Center}, func() {
				context.Text("Waiting for the sessions to say something…", ui.TextStyle{Color: theme.InkSoft})
			})
			return
		}
		backPressed := chatHeader(context, open, narrow)
		if narrow && (backPressed || context.Back()) {
			chat.showingList = true
		}
		messagesArea := ui.Layout{Direction: ui.Vertical, Width: ui.Grow(), Height: ui.Grow(), Padding: ui.PadXY(24, messagesPadding), Gap: messageGap, AlignY: ui.End}
		context.ScrollAreaFromEnd("messages "+open.Topic, messagesArea, func() {
			messages := open.Messages
			for index, message := range messages {
				firstOfRun := index == 0 || messages[index-1].From != message.From
				chat.messageRow(context, message, firstOfRun)
			}
		})
		chat.composer(context)
	})
}

// chatHeader names the open chat and who has written in it; on a narrow screen it starts with a
// button back to the list, and tells whether it was pressed.
func chatHeader(context *ui.Context, open *conversation.Chat, narrow bool) (back bool) {
	theme := context.Theme
	context.Box(ui.Layout{Width: ui.Grow(), Padding: ui.PadXY(16, 12), Gap: 12, AlignY: ui.Center}, func() {
		if narrow {
			back = context.FlatIconButton("arrow-left", "")
		}
		avatar(context, open.Topic, messageAvatar+4)
		context.Box(ui.Layout{Direction: ui.Vertical, Gap: 2}, func() {
			context.Text(open.Topic, ui.TextStyle{Weight: draw2d.Bold})
			kind := "topic"
			if open.IsInbox() {
				kind = "inbox of " + strings.TrimPrefix(open.Topic, "@")
			}
			members := shortened(strings.Join(open.Members, ", "), membersLetters)
			context.Text(kind+" · "+members, ui.TextStyle{Size: theme.SmallTextSize, Color: theme.InkSoft})
		})
	})
	return back
}

// messageRow is one message: on the left with its sender's picture, or on the right when it is
// one's own (?as=). Only the first of a run from the same sender shows the picture and the name.
func (chat *screen) messageRow(context *ui.Context, message conversation.Message, firstOfRun bool) {
	own := message.From == chat.me
	alignment := ui.Start
	if own {
		alignment = ui.End
	}
	context.Box(ui.Layout{Width: ui.Grow(), Gap: 8, AlignX: alignment, AlignY: ui.End}, func() {
		if !own {
			if firstOfRun {
				avatar(context, message.From, messageAvatar)
			} else {
				context.Box(ui.Layout{Width: ui.Fixed(messageAvatar)}, func() {})
			}
		}
		messageBubble(context, message, own, firstOfRun && !own, chat.bubbleWidth)
	})
}

// messageBubble is the rounded box with the sender's name, the text and the time.
func messageBubble(context *ui.Context, message conversation.Message, own, named bool, widest float32) {
	theme := context.Theme
	look := ui.Look{Fill: theme.Sunken, Radius: bubbleRadius}
	if own {
		look.Fill = theme.PrimaryTint
	}
	context.Frame(ui.Layout{Direction: ui.Vertical, Padding: ui.PadXY(12, 8), Gap: 4}, look, func() {
		if named {
			context.Text(message.From, ui.TextStyle{Size: theme.SmallTextSize, Weight: draw2d.Bold, Color: colourOf(message.From)})
		}
		for _, line := range strings.Split(message.Text, "\n") {
			wrappedLine(context, line, widest)
		}
		context.Box(ui.Layout{Width: ui.Grow(), AlignX: ui.End}, func() {
			context.Text("#"+strconv.FormatUint(message.Number, 10)+" · "+message.Published.Format("15:04"), ui.TextStyle{Size: theme.SmallTextSize, Color: theme.InkSoft})
		})
	})
}

// wrappedLine writes a line of a message; a long one breaks into lines at the bubble's widest.
func wrappedLine(context *ui.Context, line string, widest float32) {
	if float32(len([]rune(line)))*letterWidth <= widest {
		context.Text(line, ui.TextStyle{})
		return
	}
	context.Box(ui.Layout{Width: ui.Fixed(widest), Gap: 4, LineGap: 2, Wrap: true}, func() {
		for _, word := range strings.Fields(line) {
			context.Text(word, ui.TextStyle{})
		}
	})
}

// avatar is a round picture with a name's initials, in the name's colour.
func avatar(context *ui.Context, name string, size float32) {
	look := ui.Look{Fill: colourOf(name), Radius: size / 2}
	layout := ui.Layout{Width: ui.Fixed(size), Height: ui.Fixed(size), AlignX: ui.Center, AlignY: ui.Center}
	context.Frame(layout, look, func() {
		context.Text(conversation.Initials(name), ui.TextStyle{Size: size * 0.38, Weight: draw2d.Bold, Color: white})
	})
}

// unreadBadge is the round count of unread messages.
func unreadBadge(context *ui.Context, count int) {
	theme := context.Theme
	look := ui.Look{Fill: theme.Primary, Radius: 10}
	context.Frame(ui.Layout{Height: ui.Fixed(20), Padding: ui.PadXY(7, 0), AlignY: ui.Center}, look, func() {
		context.Text(strconv.Itoa(count), ui.TextStyle{Size: theme.SmallTextSize, Weight: draw2d.Bold, Color: theme.OnPrimary})
	})
}

// shortened is a text cut to a number of letters, on one line, with an ellipsis if it was cut.
func shortened(text string, letters int) string {
	runes := []rune(strings.ReplaceAll(text, "\n", " "))
	if len(runes) <= letters {
		return string(runes)
	}
	return string(runes[:letters]) + "…"
}
