module remote-manager/relay

go 1.21

require (
	github.com/gorilla/websocket v1.5.1
	remote-manager v0.0.0
)

replace remote-manager => ..

require golang.org/x/net v0.17.0 // indirect
