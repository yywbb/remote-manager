package version

import (
	"fmt"
	"strconv"
	"strings"
)

type SemVer struct {
	Major int
	Minor int
	Patch int
}

// ParseSemVer 解析版本号（如 "1.2.3"）
func ParseSemVer(v string) (*SemVer, error) {
	v = strings.TrimPrefix(v, "v")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid version: %s", v)
	}

	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])

	return &SemVer{Major: major, Minor: minor, Patch: patch}, nil
}

// Compare 返回: 1(a>b), 0(a==b), -1(a<b)
func (a *SemVer) Compare(b *SemVer) int {
	if a.Major != b.Major {
		if a.Major > b.Major {
			return 1
		}
		return -1
	}
	if a.Minor != b.Minor {
		if a.Minor > b.Minor {
			return 1
		}
		return -1
	}
	if a.Patch != b.Patch {
		if a.Patch > b.Patch {
			return 1
		}
		return -1
	}
	return 0
}

func (a *SemVer) IsNewer(b *SemVer) bool {
	return a.Compare(b) > 0
}
