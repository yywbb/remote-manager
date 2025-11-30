module remote-manager/cli

go 1.24.6

require (
	github.com/gorilla/websocket v1.5.1
	remote-manager v0.0.0
)

replace remote-manager => ..

require golang.org/x/net v0.17.0 // indirect
