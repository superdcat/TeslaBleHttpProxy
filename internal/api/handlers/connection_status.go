package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// connectionStatusTimeout bounds a connection_status request, waiting in the BLE queue included
// (replaced in tests).
var connectionStatusTimeout = 15 * time.Second

// ConnectionStatus serves GET /api/proxy/1/vehicles/{vin}/connection_status through the BLE queue:
// a scan alone tells whether the vehicle is in range and with which signal. It opens no session
// and never wakes the vehicle; the answer is never cached.
func ConnectionStatus(w http.ResponseWriter, r *http.Request) {
	logRequest(r, "ConnectionStatus")
	vin := mux.Vars(r)["vin"]

	var response models.Response
	response.Vin = boundedText(vin)
	response.Command = commands.ConnectionStatusCommand

	SetCacheControl(w, 0)
	defer commonDefer(w, &response)

	bc := bleControl(&response)
	if bc == nil {
		return
	}

	if problem := vinProblem(vin); problem != "" {
		// Such a VIN cannot be in range: answered as a vehicle that was not seen, without a scan.
		logInvalidVIN(r, "ConnectionStatus", problem)
		body, err := json.Marshal(control.NotSeenConnectionStatus(vin))
		if err != nil {
			response.Reason = invalidVINReason(problem)
			return
		}
		response.Result = true
		response.Reason = "The request was successfully processed."
		response.Response = body
		return
	}

	// Read the variables of the package here: the goroutine of a shared read must not.
	enqueue, budget := enqueueCommand, connectionStatusTimeout
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	drainBody(r)
	outcome, err := readShared(ctx, readKey(commands.ConnectionStatusCommand, vin), bc, budget,
		readRunner(bc, enqueue, commands.ConnectionStatusCommand, vin))
	if err != nil {
		// The client hung up, or its own deadline ended.
		logging.Debug("Stopped waiting for connection status", "Reason", err)
		response.Result = false
		response.Reason = err.Error()
		return
	}

	if !outcome.result {
		response.Result = false
		response.Reason = outcome.reason
		return
	}
	response.Result = true
	response.Reason = "The request was successfully processed."
	response.Response = outcome.response
}
