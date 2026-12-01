module github.com/d--j/go-milter/integration

go 1.26.0

require (
	github.com/d--j/go-milter v0.0.0-00010101000000-000000000000
	github.com/emersion/go-message v0.18.2
	github.com/emersion/go-sasl v0.0.0-20241020182733-b788ff22d5a6
	github.com/emersion/go-smtp v0.26.0
	golang.org/x/text v0.44.0
	golang.org/x/tools v0.53.0
)

require golang.org/x/net v0.63.0 // indirect

replace github.com/d--j/go-milter => ../
