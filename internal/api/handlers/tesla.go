package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// vehicleDataCacheEntry stores a cached endpoint data with timestamp
type vehicleDataCacheEntry struct {
	data      json.RawMessage // The JSON data for this specific endpoint
	timestamp time.Time
}

// vehicleDataCache is a thread-safe cache for VehicleData endpoints
// Key format: "VIN:endpoint" (e.g., "5YJ3E1EA1JF123456:charge_state")
var (
	vehicleDataCache    = make(map[string]*vehicleDataCacheEntry)
	vehicleDataCacheMux sync.RWMutex
)

// bodyControllerCache keeps the last successful body_controller_state per VIN for the dashboard.
// It is never used to answer body_controller_state itself.
var (
	bodyControllerCache    = make(map[string]*vehicleDataCacheEntry)
	bodyControllerCacheMux sync.RWMutex
)

// cachedEntry is a cached response and when it was fetched.
type cachedEntry struct {
	Data      json.RawMessage `json:"data"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// latestVehicleData returns the last cached data of an endpoint, however old, or nil.
func latestVehicleData(vin, endpoint string) *cachedEntry {
	vehicleDataCacheMux.RLock()
	defer vehicleDataCacheMux.RUnlock()
	if e, ok := vehicleDataCache[generateVehicleDataCacheKey(vin, endpoint)]; ok {
		return &cachedEntry{Data: e.data, UpdatedAt: e.timestamp}
	}
	return nil
}

// latestBodyControllerState returns the last successful body_controller_state, or nil.
func latestBodyControllerState(vin string) *cachedEntry {
	bodyControllerCacheMux.RLock()
	defer bodyControllerCacheMux.RUnlock()
	if e, ok := bodyControllerCache[vin]; ok {
		return &cachedEntry{Data: e.data, UpdatedAt: e.timestamp}
	}
	return nil
}

// cachedVins returns every VIN with cached vehicle data or body controller state.
func cachedVins() []string {
	seen := map[string]bool{}
	vehicleDataCacheMux.RLock()
	for key := range vehicleDataCache {
		vin, _, _ := strings.Cut(key, ":")
		seen[vin] = true
	}
	vehicleDataCacheMux.RUnlock()
	bodyControllerCacheMux.RLock()
	for vin := range bodyControllerCache {
		seen[vin] = true
	}
	bodyControllerCacheMux.RUnlock()
	vins := make([]string, 0, len(seen))
	for vin := range seen {
		vins = append(vins, vin)
	}
	return vins
}

func commonDefer(w http.ResponseWriter, response *models.Response) {
	var ret models.Ret
	ret.Response = *response

	w.Header().Set("Content-Type", "application/json")
	status := http.StatusOK
	if !response.Result {
		status = http.StatusServiceUnavailable
	}
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(ret); err != nil {
		// The client may have hung up: never stop the proxy for it.
		logging.Warn("failed to send response", "error", err)
	}
	logging.Debug("Response", "Command", response.Command, "Status", status, "Result", response.Result, "Reason", response.Reason)
}

// enqueueCommand puts a command on the BLE queue of bc. It never blocks: a full queue or a
// replaced loop is answered at once (replaced in tests).
var enqueueCommand = func(bc *control.BleControl, command string, vin string, body map[string]interface{}, response *models.ApiResponse, autoWakeup bool) error {
	return bc.PushCommand(command, vin, body, response, autoWakeup)
}

// MaxRequestBody bounds a request body: what a command reads, and what the rest of a body read
// before waiting for the BLE queue may take (UC1025). The largest legitimate body is a few
// hundred bytes.
const MaxRequestBody = 64 << 10

var (
	errBodyTooLarge   = fmt.Errorf("%w: larger than %d bytes", commands.ErrInvalidBody, MaxRequestBody)
	errBodyUnreadable = fmt.Errorf("%w: could not be read", commands.ErrInvalidBody)
)

// readCommandBody reads the body of a command, at most MaxRequestBody bytes. A body that is too
// large, or that could not be received in full, is refused: it is never executed.
func readCommandBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBody))
	if err == nil {
		return raw, nil
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, errBodyTooLarge
	}
	logging.Error("Reading body", "Error", err)
	return nil, errBodyUnreadable
}

// drainBody reads the rest of the request body: net/http watches the connection, and cancels
// the request context when the client hangs up, only once the body has been read to its end.
func drainBody(r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, MaxRequestBody))
}

// waitForCommand waits until the BLE queue finished the command or the client stops waiting.
// It returns ctx.Err() in the second case; apiResponse must then not be read.
func waitForCommand(ctx context.Context, apiResponse *models.ApiResponse) error {
	select {
	case <-apiResponse.Done():
		return nil
	case <-ctx.Done():
		select {
		case <-apiResponse.Done(): // finished at the same time: keep the outcome
			return nil
		default:
			return ctx.Err()
		}
	}
}

// bleControl returns the active BleControl, read once so a key change during the request
// cannot swap it out halfway. If there is none, it sets the response reason and returns nil.
func bleControl(response *models.Response) *control.BleControl {
	bc := control.Instance()
	if bc == nil {
		response.Reason = "BleControl is not initialized. Maybe private.pem is missing."
		response.Result = false
	}
	return bc
}

func Command(w http.ResponseWriter, r *http.Request) {
	params := mux.Vars(r)
	vin := params["vin"]
	command := params["command"]

	wait := r.URL.Query().Get("wait") == "true"
	// Commands always wake up the car automatically (except wake_up itself)
	// The wakeup parameter is ignored for commands, only used for vehicle_data
	autoWakeup := command != "wake_up"

	var response models.Response
	response.Vin = boundedText(vin)
	response.Command = boundedText(command)

	defer commonDefer(w, &response)

	bc := bleControl(&response)
	if bc == nil {
		return
	}

	//Body: read in full, bounded, then decoded
	var body map[string]interface{} = nil
	raw, readErr := readCommandBody(w, r)
	var decodeErr error
	if readErr == nil {
		decodeErr = json.NewDecoder(bytes.NewReader(raw)).Decode(&body)
	}
	unreadable := decodeErr != nil && !errors.Is(decodeErr, io.EOF)
	if unreadable && !strings.Contains(decodeErr.Error(), "cannot unmarshal bool") {
		logging.Error("Decoding body", "Error", decodeErr)
	}

	logRequestWithBody(r, "Command", body)

	// A partial decoding (e.g. {"on":true,"x":1e999} gives an UnmarshalTypeError but keeps the
	// keys already read) must never be queued; commands without body ignore the body as in 2.3.0.
	if unreadable {
		body = nil
	}

	if !commands.IsSupportedCommand(command) {
		logging.Error("Command not supported", "Command", boundedText(command))
		response.Reason = fmt.Sprintf("The command \"%s\" is not supported.", boundedText(command))
		response.Result = false
		return
	}

	// A body that is too large or was not received in full is refused, also for a command
	// that takes no body: what was cut short is never executed.
	if readErr != nil {
		logging.Error("Invalid request body", "Command", command, "Error", readErr)
		response.Reason = readErr.Error()
		response.Result = false
		return
	}

	// Refuse an invalid body before queuing it, also with wait=false. The JSON decoding error
	// is logged above; its Go text is not returned to the client.
	if err := commands.ValidateBody(command, body); err != nil {
		if unreadable {
			err = fmt.Errorf("%w: not a valid JSON object", commands.ErrInvalidBody)
		}
		logging.Error("Invalid request body", "Command", command, "Error", err)
		response.Reason = err.Error()
		response.Result = false
		return
	}

	// A VIN that cannot belong to a vehicle is refused at once, with wait=false too: queuing it
	// would cost a scan and answer a success that cannot happen.
	if problem := vinProblem(vin); problem != "" {
		logInvalidVIN(r, "Command", problem)
		response.Reason = invalidVINReason(problem)
		response.Result = false
		return
	}

	// Complete the validated body once (e.g. the id of add_charge_schedule), so that the retries
	// of the queued command all replay the same body.
	body = commands.PrepareCommandBody(command, body)

	if wait {
		ctx := r.Context()
		apiResponse := models.NewApiResponse(ctx)
		err := enqueueCommand(bc, command, vin, body, apiResponse, autoWakeup)
		if err == nil {
			err = waitForCommand(ctx, apiResponse)
		}
		if err != nil {
			// The client stopped waiting: it will not read this answer (see UC1005).
			logging.Debug("Client stopped waiting for command", "Command", command, "Reason", err)
			response.Result = false
			response.Reason = err.Error()
			return
		}

		if apiResponse.Result {
			response.Result = true
			response.Reason = "The command was successfully processed."
			response.Response = apiResponse.Response
		} else {
			response.Result = false
			response.Reason = apiResponse.Error
		}
		return
	}

	// wait=false: detached from the request. Never blocks: a command that was not even queued
	// (queue full, loop replaced) must not look accepted.
	if err := enqueueCommand(bc, command, vin, body, nil, autoWakeup); err != nil {
		response.Result = false
		response.Reason = err.Error()
		return
	}
	response.Result = true
	response.Reason = "The command was successfully received and will be processed shortly."
}

// generateVehicleDataCacheKey creates a unique cache key for a specific VIN and endpoint
func generateVehicleDataCacheKey(vin string, endpoint string) string {
	return vin + ":" + endpoint
}

func VehicleData(w http.ResponseWriter, r *http.Request) {
	logRequest(r, "VehicleData")
	params := mux.Vars(r)
	vin := params["vin"]
	command := "vehicle_data"

	var endpoints []string
	endpointsString := r.URL.Query().Get("endpoints")
	if endpointsString != "" {
		endpoints = strings.Split(endpointsString, ";")
	} else {
		endpoints = commands.DefaultVehicleDataEndpoints()
	}

	var response models.Response
	response.Vin = boundedText(vin)
	response.Command = boundedText(command)

	for _, endpoint := range endpoints {
		if !commands.IsSupportedEndpoint(endpoint) {
			logging.Error("Endpoint not supported", "Endpoint", boundedText(endpoint))
			response.Reason = fmt.Sprintf("The endpoint \"%s\" is not supported.", boundedText(endpoint))
			response.Result = false
			commonDefer(w, &response)
			return
		}
	}

	defer commonDefer(w, &response)

	bc := bleControl(&response)
	if bc == nil {
		return
	}
	if problem := vinProblem(vin); problem != "" {
		logInvalidVIN(r, "VehicleData", problem)
		response.Reason = invalidVINReason(problem)
		return
	}

	cacheTime := time.Duration(config.AppConfig.VehicleDataCacheTime) * time.Second
	fetchVehicleData(r.Context(), bc, vin, endpoints, cacheTime, WakeupRequested(r), &response) // fork: UC1026 — one rule for "wake the vehicle"
}

// fetchVehicleData fills response with the endpoints: from the cache where an entry is younger
// than cacheTime, the rest over BLE, which is then cached. If the BLE request fails, it falls
// back to what is cached. wakeup wakes the car if it is asleep.
func fetchVehicleData(ctx context.Context, bc *control.BleControl, vin string, endpoints []string, cacheTime time.Duration, wakeup bool, response *models.Response) {
	// Check cache for each endpoint
	vehicleDataCacheMux.RLock()
	cachedData := make(map[string]json.RawMessage) // endpoint -> cached data
	missingEndpoints := []string{}

	for _, endpoint := range endpoints {
		cacheKey := generateVehicleDataCacheKey(vin, endpoint)
		cachedEntry, exists := vehicleDataCache[cacheKey]
		if exists {
			age := time.Since(cachedEntry.timestamp)
			if age < cacheTime {
				// Cache hit for this endpoint
				cachedData[endpoint] = cachedEntry.data
				logging.Debug("VehicleData endpoint cache hit", "VIN", vin, "Endpoint", endpoint, "Age", age)
			} else {
				// Cache expired for this endpoint
				logging.Debug("VehicleData endpoint cache expired", "VIN", vin, "Endpoint", endpoint, "Age", age)
				missingEndpoints = append(missingEndpoints, endpoint)
			}
		} else {
			// Cache miss for this endpoint
			logging.Debug("VehicleData endpoint cache miss", "VIN", vin, "Endpoint", endpoint)
			missingEndpoints = append(missingEndpoints, endpoint)
		}
	}
	vehicleDataCacheMux.RUnlock()

	// If all endpoints are cached, construct response from cache
	if len(missingEndpoints) == 0 {
		logging.Debug("VehicleData fully served from cache", "VIN", vin)
		// Build response from cached endpoints
		combinedResponse := make(map[string]json.RawMessage)
		for _, endpoint := range endpoints {
			combinedResponse[endpoint] = cachedData[endpoint]
		}
		responseJson, err := json.Marshal(combinedResponse)
		if err != nil {
			response.Result = false
			response.Reason = fmt.Sprintf("Failed to marshal cached response: %s", err)
			return
		}
		response.Result = true
		response.Reason = "The request was successfully processed."
		response.Response = responseJson
		return
	}

	// Some endpoints missing/expired - fetch from BLE
	apiResponse := models.NewApiResponse(ctx)
	err := enqueueCommand(bc, "vehicle_data", vin, map[string]interface{}{"endpoints": endpoints}, apiResponse, wakeup)
	if err == nil {
		err = waitForCommand(ctx, apiResponse)
	}
	if err != nil {
		// The client stopped waiting: handled as a failed BLE fetch, as when the queue reports it.
		logging.Debug("Client stopped waiting for vehicle data", "Reason", err)
		apiResponse = &models.ApiResponse{Error: err.Error()}
	}

	if apiResponse.Result {
		// Parse the BLE response to extract individual endpoint data
		var fetchedData map[string]json.RawMessage
		if err := json.Unmarshal(apiResponse.Response, &fetchedData); err != nil {
			response.Result = false
			response.Reason = fmt.Sprintf("Failed to unmarshal BLE response: %s", err)
			return
		}

		// Store each endpoint separately in cache and merge with cached data
		vehicleDataCacheMux.Lock()
		combinedResponse := make(map[string]json.RawMessage)

		// Add cached endpoints that are still valid
		for endpoint, data := range cachedData {
			combinedResponse[endpoint] = data
		}

		// Add freshly fetched endpoints and cache them
		for endpoint, data := range fetchedData {
			combinedResponse[endpoint] = data
			cacheKey := generateVehicleDataCacheKey(vin, endpoint)
			vehicleDataCache[cacheKey] = &vehicleDataCacheEntry{
				data:      data,
				timestamp: time.Now(),
			}
			logging.Debug("VehicleData endpoint cached", "VIN", vin, "Endpoint", endpoint)
		}
		vehicleDataCacheMux.Unlock()

		// Build final response combining cached and fresh data
		responseJson, err := json.Marshal(combinedResponse)
		if err != nil {
			response.Result = false
			response.Reason = fmt.Sprintf("Failed to marshal combined response: %s", err)
			return
		}

		response.Result = true
		response.Reason = "The request was successfully processed."
		response.Response = responseJson
	} else {
		// BLE fetch failed - try to serve from cache if available
		if len(cachedData) > 0 {
			logging.Debug("BLE fetch failed, serving partial data from cache", "VIN", vin, "CachedEndpoints", len(cachedData))
			combinedResponse := make(map[string]json.RawMessage)
			for endpoint, data := range cachedData {
				combinedResponse[endpoint] = data
			}
			responseJson, err := json.Marshal(combinedResponse)
			if err != nil {
				response.Result = false
				response.Reason = apiResponse.Error
				return
			}
			response.Result = true
			response.Reason = "The request was partially processed from cache. Some data may be stale."
			response.Response = responseJson
		} else {
			response.Result = false
			response.Reason = apiResponse.Error
		}
	}
}

// bodyControllerStateTimeout bounds a body_controller_state request, waiting in the BLE queue
// included, as the 15 s of wimaha 2.3.0 (replaced in tests).
var bodyControllerStateTimeout = 15 * time.Second

// BodyControllerState serves GET /api/1/vehicles/{vin}/body_controller_state through the BLE
// queue (VCSEC domain, never wakes the vehicle): it waits for the command in progress and reuses
// its connection for the same VIN.
func BodyControllerState(w http.ResponseWriter, r *http.Request) {
	logRequest(r, "BodyControllerState")
	params := mux.Vars(r)
	vin := params["vin"]

	var response models.Response
	response.Vin = boundedText(vin)
	response.Command = commands.BodyControllerStateCommand

	defer commonDefer(w, &response)

	bc := bleControl(&response)
	if bc == nil {
		return
	}
	if problem := vinProblem(vin); problem != "" {
		logInvalidVIN(r, "BodyControllerState", problem)
		response.Reason = invalidVINReason(problem)
		return
	}

	// Read the variables of the package here: the goroutine of a shared read must not.
	enqueue, budget := enqueueCommand, bodyControllerStateTimeout
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	drainBody(r)
	outcome, err := readShared(ctx, readKey(commands.BodyControllerStateCommand, vin), bc, budget,
		readRunner(bc, enqueue, commands.BodyControllerStateCommand, vin))
	if err != nil {
		// The client hung up, or its own deadline ended.
		logging.Debug("Stopped waiting for body controller state", "Reason", err)
		response.Result = false
		response.Reason = err.Error()
		return
	}

	if !outcome.result {
		response.Result = false
		response.Reason = outcome.reason
		return
	}
	bodyControllerCacheMux.Lock()
	bodyControllerCache[vin] = &vehicleDataCacheEntry{data: outcome.response, timestamp: time.Now()}
	bodyControllerCacheMux.Unlock()
	SetCacheControl(w, config.AppConfig.CacheMaxAge)
	response.Result = true
	response.Reason = "The request was successfully processed."
	response.Response = outcome.response
}

// readRunner returns the read of command for vin that a shared read runs: it queues the command
// without body and waits for the BLE queue to finish it. The second result closes when the queue
// released the command, which happens even when nobody waits for it any more.
func readRunner(bc *control.BleControl, enqueue func(*control.BleControl, string, string, map[string]interface{}, *models.ApiResponse, bool) error, command, vin string) func(context.Context) (readOutcome, <-chan struct{}) {
	return func(ctx context.Context) (readOutcome, <-chan struct{}) {
		apiResponse := models.NewApiResponse(ctx)
		if err := enqueue(bc, command, vin, nil, apiResponse, false); err != nil {
			closed := make(chan struct{})
			close(closed) // the queue refused it: it holds nothing
			return readOutcome{reason: err.Error()}, closed
		}
		if err := waitForCommand(ctx, apiResponse); err != nil {
			// Queue busy beyond the deadline, or every client hung up.
			return readOutcome{reason: err.Error()}, apiResponse.Done()
		}
		if !apiResponse.Result {
			return readOutcome{reason: apiResponse.Error}, apiResponse.Done()
		}
		return readOutcome{result: true, response: apiResponse.Response}, apiResponse.Done()
	}
}

func logRequest(r *http.Request, handler string) {
	logging.Debug("Received HTTP request", "Handler", handler, "Method", r.Method, "Endpoint", requestURL(r), "Client", r.RemoteAddr)
}

// maxLoggedBody is the size above which a request body is summarized in the in-memory log
// instead of being kept as a map (the ring keeps thousands of entries).
const maxLoggedBody = 1024

// maxLoggedBodyRunes bounds the summary of a large body.
const maxLoggedBodyRunes = 256

func logRequestWithBody(r *http.Request, handler string, body map[string]interface{}) {
	logging.Debug("Received HTTP request", "Handler", handler, "Method", r.Method, "Endpoint", requestURL(r), "Client", r.RemoteAddr, "Body", loggedBody(body))
}

// loggedBody returns body unchanged when it is small, so that /api/logs keeps a JSON object;
// otherwise a bounded text with the number of keys.
func loggedBody(body map[string]interface{}) interface{} {
	if len(body) == 0 {
		return body
	}
	text := fmt.Sprint(body)
	if len(text) <= maxLoggedBody {
		return body
	}
	return fmt.Sprintf("%d keys: %s", len(body), boundRunes(text, maxLoggedBodyRunes))
}

func SetCacheControl(w http.ResponseWriter, maxAge int) {
	if maxAge > 0 {
		w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d, must-revalidate", maxAge))
	} else {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	}
}
