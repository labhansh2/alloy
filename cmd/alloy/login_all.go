package main

type loginOutcome struct {
	Resource string `json:"resource"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	Code     string `json:"code,omitempty"`
}

type loginReport struct {
	Server  string         `json:"server"`
	OK      bool           `json:"ok"`
	Results []loginOutcome `json:"results"`
}
