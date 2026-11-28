package api

import (
	_ "embed"

	"github.com/gin-gonic/gin"
)

//go:embed fork_accounts.html
var forkAccountsHTML []byte

func serveForkAccounts(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Data(200, "text/html; charset=utf-8", forkAccountsHTML)
}
