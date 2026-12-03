package main

import (
	"log"

	"github.com/egoist/mygo"
)

// configureWindowClose keeps the window alive in the tray and lets explicit quits close it.
func configureWindowClose(window *mygo.Window) {
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "mc-gui", Icon: logoPNG, ToolTip: "MC GUI"})
	buttons := []string{"完全退出", "取消"}
	message := "要完全退出 MC GUI 吗？"
	if err != nil {
		log.Printf("无法创建系统托盘图标：%v", err)
	} else {
		buttons = []string{"最小化到托盘", "完全退出", "取消"}
		message = "要最小化到系统托盘，还是完全退出 MC GUI？"
		show := func() {
			window.Show()
			if window.IsMinimized() {
				window.Restore()
			}
			window.Focus()
		}
		menu := mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开 MC GUI", Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			{Label: "完全退出", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		})
		tray.OnClick(show)
		tray.OnRightClick(func() {
			tray.SetMenu(menu)
			tray.PopUpMenu()
			tray.SetMenu(nil)
		})
		window.OnClosed(tray.Destroy)
	}

	var quitting, prompting bool
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	mygo.App.OnQuitCanceled(func() { quitting = false })
	window.OnClose(func(event *mygo.CloseEvent) {
		if quitting {
			return
		}
		event.PreventDefault()
		if prompting {
			return
		}
		prompting = true
		go func() {
			cancelButton := len(buttons) - 1
			result, err := mygo.Dialog.Message(mygo.MessageOptions{
				Parent: window, Type: mygo.MessageQuestion, Title: "关闭 MC GUI", Message: message,
				Buttons: buttons, DefaultButton: cancelButton, CancelButton: cancelButton,
			})
			mygo.RunOnMain(func() {
				prompting = false
				if err != nil || quitting {
					return
				}
				switch {
				case result.Button == cancelButton-1:
					mygo.App.Quit()
				case tray != nil && result.Button == 0:
					window.Hide()
				}
			})
		}()
	})
}
