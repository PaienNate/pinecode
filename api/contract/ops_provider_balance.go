package contract

import (
	"encoding/json"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type ProviderBalanceConfig struct {
	Adapter      string  `json:"adapter" enum:"off,deepseek,newapi,glm-coding,commandcode,agy"`
	Endpoint     string  `json:"endpoint,omitempty"`
	UserID       string  `json:"userID,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	QuotaPerUnit float64 `json:"quotaPerUnit,omitempty"`
}
type ProviderBalanceAmount struct {
	Kind      string `json:"kind" enum:"balance"`
	ID        string `json:"id"`
	Remaining string `json:"remaining"`
	Unit      string `json:"unit"`
	Used      string `json:"used,omitempty"`
	Granted   string `json:"granted,omitempty"`
	ToppedUp  string `json:"toppedUp,omitempty"`
}
type ProviderBalanceWindow struct {
	Kind             string     `json:"kind" enum:"window"`
	ID               string     `json:"id"`
	Label            string     `json:"label"`
	Window           string     `json:"window" enum:"five_hour,weekly,monthly,unknown"`
	SourceUnit       string     `json:"sourceUnit,omitempty"`
	UsedPercent      float64    `json:"usedPercent"`
	RemainingPercent float64    `json:"remainingPercent"`
	ResetsAt         *time.Time `json:"resetsAt,omitempty"`
}
type ProviderBalanceEntry struct {
	Value any `json:"-"`
}

func (u ProviderBalanceEntry) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *ProviderBalanceEntry) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }
func (ProviderBalanceEntry) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "ProviderBalanceEntry", reflect.TypeOf(ProviderBalanceAmount{}), reflect.TypeOf(ProviderBalanceWindow{}))
}

type ProviderBalance struct {
	ProviderID    ProviderID             `json:"providerID"`
	Name          string                 `json:"name"`
	Adapter       string                 `json:"adapter"`
	State         string                 `json:"state" enum:"off,unqueried,ready,stale,error,disabled"`
	Entries       []ProviderBalanceEntry `json:"entries"`
	Plan          string                 `json:"plan,omitempty"`
	Available     *bool                  `json:"available,omitempty"`
	Warnings      []string               `json:"warnings"`
	Error         string                 `json:"error,omitempty"`
	LastSuccessAt *time.Time             `json:"lastSuccessAt,omitempty"`
	LastAttemptAt *time.Time             `json:"lastAttemptAt,omitempty"`
	NextRefreshAt *time.Time             `json:"nextRefreshAt,omitempty"`
}
type ProviderBalanceListRequest struct{}
type ProviderBalanceListResponse struct {
	Body struct {
		Data []ProviderBalance `json:"data"`
	}
}
type ProviderBalanceRefreshRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
}
type ProviderBalanceRefreshResponse struct {
	Body struct {
		Data ProviderBalance `json:"data"`
	}
}

func registerProviderBalance(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{OperationID: "provider.balance.list", Method: "GET", Path: "/api/provider/balances", Tags: []string{"provider"}, Summary: "List account balance snapshots"}, wrap[ProviderBalanceListRequest, ProviderBalanceListResponse]("provider.balance.list", h))
	huma.Register(api, huma.Operation{OperationID: "provider.balance.refresh", Method: "POST", Path: "/api/provider/{providerID}/balance/refresh", Tags: []string{"provider"}, Summary: "Refresh one account balance"}, wrap[ProviderBalanceRefreshRequest, ProviderBalanceRefreshResponse]("provider.balance.refresh", h))
}
