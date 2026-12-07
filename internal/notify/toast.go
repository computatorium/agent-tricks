package notify

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// toastScript shows a Windows toast. The message arrives as base64 JSON, an
// alphabet that cannot end the string literal, so no message text is ever
// parsed as PowerShell. A reminder toast stays until dismissed and Windows
// requires it to carry a button, hence the Dismiss action.
const toastScript = `$d=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s'))|ConvertFrom-Json;` +
	`[void][Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime];` +
	`[void][Windows.Data.Xml.Dom.XmlDocument,Windows.Data.Xml.Dom.XmlDocument,ContentType=WindowsRuntime];` +
	`$e={param($s)[Security.SecurityElement]::Escape($s)};` +
	`$scenario=if($d.persist){' scenario="reminder"'}else{''};` +
	`$button=if($d.persist){'<actions><action content="Dismiss" arguments="dismiss" activationType="system"/></actions>'}else{''};` +
	`$audio=if($d.sound){''}else{'<audio silent="true"/>'};` +
	`$x=New-Object Windows.Data.Xml.Dom.XmlDocument;` +
	`$x.LoadXml("<toast$scenario><visual><binding template=""ToastGeneric""><text>$(& $e $d.title)</text><text>$(& $e $d.body)</text></binding></visual>$button$audio</toast>");` +
	`$t=New-Object Windows.UI.Notifications.ToastNotification $x;$t.Tag=$d.group;$t.Group='ax';` +
	`[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($t)`

type toastData struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	Group   string `json:"group"`
	Persist bool   `json:"persist"`
	Sound   bool   `json:"sound"`
}

func toastCommand(shell string, m Message, persist, sound bool) []string {
	group := m.Group
	if group == "" {
		group = string(m.Event)
	}
	data, err := json.Marshal(toastData{clean(m.Title), clean(m.Body), group, persist, sound})
	if err != nil { // a struct of strings and bools cannot fail to encode
		data = []byte("{}")
	}
	script := fmt.Sprintf(toastScript, base64.StdEncoding.EncodeToString(data))
	return []string{shell, "-NoProfile", "-NonInteractive", "-Command", script}
}
