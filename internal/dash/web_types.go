package dash

import "agenttricks/internal/usage"

type webView struct {
	Scope          *webScope       `json:"scope,omitempty"`
	Pulse          *WidgetData     `json:"pulse,omitempty"`
	Screen         screenID        `json:"screen"`
	Screens        []webScreen     `json:"screens"`
	Filter         string          `json:"filter"`
	Description    string          `json:"description"`
	Range          usage.Range     `json:"range"`
	Ranges         []usage.Range   `json:"ranges"`
	Offline        bool            `json:"offline"`
	Ready          bool            `json:"ready"`
	Progress       int             `json:"progress"`
	Status         string          `json:"status"`
	Table          *webTable       `json:"table,omitempty"`
	Groups         []webGroup      `json:"groups,omitempty"`
	Detail         *webDetail      `json:"detail,omitempty"`
	Team           *webTeamOptions `json:"team,omitempty"`
	Settings       []webSetting    `json:"settings,omitempty"`
	Tips           []webTip        `json:"tips,omitempty"`
	Widgets        []Widget        `json:"widgets,omitempty"`
	Adaptive       bool            `json:"adaptive"`
	Layout         Layout          `json:"layout,omitempty"`
	LayoutRevision string          `json:"layout_revision"`
	Sizes          []WidgetSize    `json:"sizes,omitempty"`
	Catalog        []WidgetSpec    `json:"catalog,omitempty"`
}

type webScreen struct {
	ID       screenID `json:"id"`
	Title    string   `json:"title"`
	Question string   `json:"question"`
}

type webTable struct {
	Columns []webColumn `json:"columns"`
	Rows    []webRow    `json:"rows"`
}

type webColumn struct {
	Title string `json:"title"`
	Right bool   `json:"right"`
}

type webDrill struct {
	Dimension usage.Dimension `json:"dimension,omitempty"`
	Value     string          `json:"value,omitempty"`
}

type webRow struct {
	webDrill
	Description string          `json:"description,omitempty"`
	Age         string          `json:"age,omitempty"`
	Cells       []string        `json:"cells"`
	Numbers     map[int]float64 `json:"numbers,omitempty"`
}

type webDetail struct {
	Provider      string      `json:"provider,omitempty"`
	Account       string      `json:"account,omitempty"`
	Range         usage.Range `json:"range,omitempty"`
	AccountID     string      `json:"account_id,omitempty"`
	AccountAction string      `json:"account_action,omitempty"`
	Title         string      `json:"title"`
	Groups        []webGroup  `json:"groups"`
	Filter        string      `json:"filter,omitempty"`
}

type webTip struct {
	Command string `json:"command"`
	Screen  string `json:"screen,omitempty"`
	ID      string `json:"id"`
	Text    string `json:"text"`
	Detail  string `json:"detail,omitempty"`
}
