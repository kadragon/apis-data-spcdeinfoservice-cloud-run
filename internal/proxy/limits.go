package proxy

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequestLimits bounds work shared by both Workers, including retries.
func RequestLimits() gin.HandlerFunc {
	slots := make(chan struct{}, 32)
	return func(c *gin.Context) {
		if len(c.Request.RequestURI) > 8192 {
			c.AbortWithStatus(http.StatusRequestURITooLong)
			return
		}
		if c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) > 0 {
			c.AbortWithStatus(http.StatusRequestEntityTooLarge)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			c.Next()
		default:
			c.AbortWithStatus(http.StatusTooManyRequests)
		}
	}
}
