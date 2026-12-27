// jiying_msg_stats.go: 消息统计、限流计数、flush 定时器与调用指标。
package core

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"jiying/middleware/utils"
)

func jiyingAPILogs(c *gin.Context) {
	tail := 300
	if v := c.Query("tail"); v != "" {
		fmt.Sscan(v, &tail)
	}
	if tail <= 0 || tail > 2000 {
		tail = 300
	}
	day := c.Query("day")
	if day == "" {
		day = time.Now().Format("20060102")
	}
	day = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, day)
	if len(day) != 8 {
		jiyingErr(c, "日期格式错误")
		return
	}
	path := filepath.Join(utils.GetResHome(), "logs", day+".log")
	lines, err := readTailLines(path, tail, maxLogTailBytes)
	if err != nil {
		jiyingJSON(c, gin.H{"day": day, "lines": []string{}})
		return
	}
	jiyingJSON(c, gin.H{"day": day, "lines": lines})
}
