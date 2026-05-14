package alerts

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

type userAlertUpsertRequest struct {
	Min       uint8    `json:"min"`
	Value     float64  `json:"value"`
	Name      string   `json:"name"`
	Target    string   `json:"target"`
	Systems   []string `json:"systems"`
	Overwrite bool     `json:"overwrite"`
}

type userAlertDeleteRequest struct {
	Name    string   `json:"name"`
	Target  string   `json:"target"`
	Systems []string `json:"systems"`
}

type userAlertBatchRequest struct {
	Upserts []userAlertUpsertRequest `json:"upserts"`
	Deletes []userAlertDeleteRequest `json:"deletes"`
}

type userAlertChanges struct {
	UserID  string
	Upserts []userAlertUpsertRequest
	Deletes []userAlertDeleteRequest
}

type userAlertQuery struct {
	SystemID string
	Name     string
	UserID   string
	Target   string
}

type userAlertStore struct {
	app        core.App
	collection *core.Collection
	userID     string
}

// UpsertUserAlerts handles API request to create or update alerts for a user
// across multiple systems (POST /api/beszel/user-alerts)
func UpsertUserAlerts(e *core.RequestEvent) error {
	userID := e.Auth.Id
	reqData := userAlertUpsertRequest{}
	err := e.BindBody(&reqData)
	if err != nil || userID == "" || !isValidUpsertRequest(reqData) {
		return e.BadRequestError("Bad data", err)
	}

	_, err = saveUserAlertChanges(e.App, userAlertChanges{UserID: userID, Upserts: []userAlertUpsertRequest{reqData}})
	if err != nil {
		return err
	}

	return e.JSON(http.StatusOK, map[string]any{"success": true})
}

// BatchUserAlerts handles API request to apply alert creates, updates, and deletes atomically.
func BatchUserAlerts(e *core.RequestEvent) error {
	userID := e.Auth.Id
	reqData := userAlertBatchRequest{}
	err := e.BindBody(&reqData)
	if err != nil || userID == "" || !isValidBatchRequest(reqData) {
		return e.BadRequestError("Bad data", err)
	}

	deleted, err := saveUserAlertChanges(e.App, userAlertChanges{
		UserID:  userID,
		Upserts: reqData.Upserts,
		Deletes: reqData.Deletes,
	})
	if err != nil {
		return err
	}

	return e.JSON(http.StatusOK, map[string]any{
		"success": true,
		"upserts": len(reqData.Upserts),
		"deleted": deleted,
	})
}

// DeleteUserAlerts handles API request to delete alerts for a user across multiple systems
// (DELETE /api/beszel/user-alerts)
func DeleteUserAlerts(e *core.RequestEvent) error {
	userID := e.Auth.Id
	reqData := userAlertDeleteRequest{}
	err := e.BindBody(&reqData)
	if err != nil || userID == "" || !isValidDeleteRequest(reqData) {
		return e.BadRequestError("Bad data", err)
	}

	numDeleted, err := saveUserAlertChanges(e.App, userAlertChanges{UserID: userID, Deletes: []userAlertDeleteRequest{reqData}})
	if err != nil {
		return err
	}

	return e.JSON(http.StatusOK, map[string]any{"success": true, "count": numDeleted})
}

func saveUserAlertChanges(app core.App, changes userAlertChanges) (uint16, error) {
	var numDeleted uint16
	err := app.RunInTransaction(func(txApp core.App) error {
		deleted, err := deleteUserAlerts(txApp, changes.UserID, changes.Deletes)
		if err != nil {
			return err
		}
		numDeleted = deleted
		return upsertUserAlerts(txApp, changes.UserID, changes.Upserts)
	})
	return numDeleted, err
}

func upsertUserAlerts(txApp core.App, userID string, upserts []userAlertUpsertRequest) error {
	alertsCollection, err := txApp.FindCachedCollectionByNameOrId("alerts")
	if err != nil {
		return err
	}
	store := userAlertStore{app: txApp, collection: alertsCollection, userID: userID}
	for _, reqData := range upserts {
		for _, systemID := range reqData.Systems {
			if err := upsertUserAlert(store, systemID, reqData); err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertUserAlert(store userAlertStore, systemID string, reqData userAlertUpsertRequest) error {
	if reqData.Name == "ProcessStatus" {
		if reqData.Target == "" {
			return errors.New("target (regex pattern) is required for ProcessStatus")
		}
		if _, err := regexp.Compile(reqData.Target); err != nil {
			return errors.New("invalid regex pattern: " + err.Error())
		}
	}
	query := userAlertQuery{SystemID: systemID, Name: reqData.Name, UserID: store.userID, Target: reqData.Target}
	filter, params := userAlertFilter(query)
	alertRecord, err := store.app.FindFirstRecordByFilter(store.collection, filter, params)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !reqData.Overwrite && alertRecord != nil {
		return nil
	}
	if alertRecord == nil {
		alertRecord = core.NewRecord(store.collection)
		alertRecord.Set("user", store.userID)
		alertRecord.Set("system", systemID)
		alertRecord.Set("name", reqData.Name)
		alertRecord.Set("target", reqData.Target)
	}
	alertRecord.Set("value", reqData.Value)
	alertRecord.Set("min", reqData.Min)
	return store.app.SaveNoValidate(alertRecord)
}

func deleteUserAlerts(txApp core.App, userID string, deletes []userAlertDeleteRequest) (uint16, error) {
	var numDeleted uint16
	for _, reqData := range deletes {
		for _, systemID := range reqData.Systems {
			query := userAlertQuery{SystemID: systemID, Name: reqData.Name, UserID: userID, Target: reqData.Target}
			deleted, err := deleteUserAlert(txApp, query)
			if err != nil {
				return numDeleted, err
			}
			if deleted {
				numDeleted++
			}
		}
	}
	return numDeleted, nil
}

func deleteUserAlert(txApp core.App, query userAlertQuery) (bool, error) {
	filter, params := userAlertFilter(query)
	alertRecord, err := txApp.FindFirstRecordByFilter("alerts", filter, params)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, txApp.Delete(alertRecord)
}

func userAlertFilter(query userAlertQuery) (string, dbx.Params) {
	filter := "system={:system} && name={:name} && user={:user}"
	params := dbx.Params{"system": query.SystemID, "name": query.Name, "user": query.UserID}
	if query.Target != "" {
		filter += " && target={:target}"
		params["target"] = query.Target
	} else {
		filter += " && (target='' || target=null)"
	}
	return filter, params
}

func isValidBatchRequest(reqData userAlertBatchRequest) bool {
	if len(reqData.Upserts) == 0 && len(reqData.Deletes) == 0 {
		return false
	}
	for _, upsert := range reqData.Upserts {
		if !isValidUpsertRequest(upsert) {
			return false
		}
	}
	for _, deleteReq := range reqData.Deletes {
		if !isValidDeleteRequest(deleteReq) {
			return false
		}
	}
	return true
}

func isValidUpsertRequest(reqData userAlertUpsertRequest) bool {
	return reqData.Name != "" && len(reqData.Systems) > 0
}

func isValidDeleteRequest(reqData userAlertDeleteRequest) bool {
	return reqData.Name != "" && len(reqData.Systems) > 0
}

// SendTestNotification handles API request to send a test notification to a specified Shoutrrr URL
func (am *AlertManager) SendTestNotification(e *core.RequestEvent) error {
	var data struct {
		URL string `json:"url"`
	}
	err := e.BindBody(&data)
	if err != nil || data.URL == "" {
		return e.BadRequestError("URL is required", err)
	}
	// Only allow admins to send test notifications to internal URLs
	if !e.Auth.IsSuperuser() && e.Auth.GetString("role") != "admin" {
		internalURL, err := isInternalURL(data.URL)
		if err != nil {
			return e.BadRequestError(err.Error(), nil)
		}
		if internalURL {
			return e.ForbiddenError("Only admins can send to internal destinations", nil)
		}
	}
	err = am.SendShoutrrrAlert(data.URL, "Test Alert", "This is a notification from Beszel.", am.hub.Settings().Meta.AppURL, "View Beszel")
	if err != nil {
		return e.JSON(200, map[string]string{"err": err.Error()})
	}
	return e.JSON(200, map[string]bool{"err": false})
}

// isInternalURL checks if the given shoutrrr URL points to an internal destination (localhost or private IP)
func isInternalURL(rawURL string) (bool, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false, err
	}

	host := parsedURL.Hostname()
	if host == "" {
		return false, nil
	}

	if strings.EqualFold(host, "localhost") {
		return true, nil
	}

	if ip := net.ParseIP(host); ip != nil {
		return isInternalIP(ip), nil
	}

	// Some Shoutrrr URLs use the host position for service identifiers rather than a
	// network hostname (for example, discord://token@webhookid). Restrict DNS lookups
	// to names that look like actual hostnames so valid service URLs keep working.
	if !strings.Contains(host, ".") {
		return false, nil
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return false, nil
	}

	if slices.ContainsFunc(ips, isInternalIP) {
		return true, nil
	}

	return false, nil
}

func isInternalIP(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified()
}
