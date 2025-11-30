module remote-manager/agent

go 1.24.6

require (
	github.com/gorilla/websocket v1.5.1
	golang.org/x/text v0.14.0
	remote-manager v0.0.0
)

replace remote-manager => ..

require golang.org/x/net v0.17.0 // indirect
