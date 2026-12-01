// Package api implements the HTTP API that bwa serve runs: routing on the
// standard library's ServeMux, request validation, JSON responses,
// logging and panic-recovery middleware, and graceful shutdown.
//
// Every error response is {"error": "message"} with a matching status.
// Win rates are wins over games with a known result, and every response
// with a win rate also reports the total games and the games with a
// known result.
package api
