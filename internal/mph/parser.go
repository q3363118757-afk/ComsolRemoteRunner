package mph

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// StudyStep represents a single step inside a COMSOL Study (e.g. Stationary, Transient).
type StudyStep struct {
	Op   string `json:"op"`
	Tag  string `json:"tag"`
	Name string `json:"name"`
}

// StudyInfo represents a COMSOL Study parsed from dmodel.xml (e.g. std1, std2).
type StudyInfo struct {
	Tag   string      `json:"tag"`
	Name  string      `json:"name"`
	Steps []StudyStep `json:"steps"`
}

// ModelMetadata holds locally parsed information from a .mph archive.
type ModelMetadata struct {
	FilePath       string      `json:"filePath"`
	FileName       string      `json:"fileName"`
	FileSize       int64       `json:"fileSize"`
	RawFileVersion string      `json:"rawFileVersion"`
	ComsolVersion  string      `json:"comsolVersion"`
	UsedLicenses   []string    `json:"usedLicenses"`
	PhysicsModules []string    `json:"physicsModules"`
	Studies        []StudyInfo `json:"studies"`
	ParseWarnings  []string    `json:"parseWarnings"`
}

// VersionCheck describes compatibility between a model's COMSOL version and the remote workstation.
type VersionCheck struct {
	Status  string `json:"status"`  // "match", "compatible", "incompatible", "unknown"
	Message string `json:"message"`
}

// ParseFile inspects a local .mph file (which is a ZIP container) without requiring COMSOL.
func ParseFile(filePath string) (*ModelMetadata, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("无法读取文件信息: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("所选路径是目录而非 .mph 文件")
	}

	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("无法按 COMSOL .mph (ZIP) 格式解析该文件: %w", err)
	}
	defer zr.Close()

	meta := &ModelMetadata{
		FilePath:       filePath,
		FileName:       filepath.Base(filePath),
		FileSize:       stat.Size(),
		UsedLicenses:   []string{},
		PhysicsModules: []string{},
		Studies:        []StudyInfo{},
		ParseWarnings:  []string{},
	}

	entryMap := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		entryMap[strings.ToLower(f.Name)] = f
	}

	// 1. fileversion
	if f, ok := entryMap["fileversion"]; ok {
		if raw, err := readZipText(f, 4096); err == nil {
			meta.RawFileVersion = strings.TrimSpace(raw)
			meta.ComsolVersion = extractComsolVersion(meta.RawFileVersion)
		}
	}

	// 2. usedlicenses.txt
	if f, ok := entryMap["usedlicenses.txt"]; ok {
		if raw, err := readZipText(f, 64*1024); err == nil {
			seen := make(map[string]struct{})
			for _, line := range strings.Split(raw, "\n") {
				item := strings.TrimSpace(line)
				if item == "" {
					continue
				}
				if _, exists := seen[item]; !exists {
					seen[item] = struct{}{}
					meta.UsedLicenses = append(meta.UsedLicenses, item)
				}
			}
		}
	}

	// 3. modelinfo.xml
	if f, ok := entryMap["modelinfo.xml"]; ok {
		if err := parseModelInfoXML(f, meta); err != nil {
			meta.ParseWarnings = append(meta.ParseWarnings, fmt.Sprintf("解析 modelinfo.xml 时出现提示: %v", err))
		}
	}

	// 4. dmodel.xml (Studies & StudyFeatures)
	if f, ok := entryMap["dmodel.xml"]; ok {
		studies, err := parseDModelStudies(f)
		if err != nil {
			meta.ParseWarnings = append(meta.ParseWarnings, fmt.Sprintf("解析 dmodel.xml 时出现提示: %v", err))
		} else {
			meta.Studies = studies
		}
	} else {
		meta.ParseWarnings = append(meta.ParseWarnings, "未在 .mph 中找到 dmodel.xml，提交时将采用默认研究顺序")
	}

	if meta.ComsolVersion == "" {
		meta.ParseWarnings = append(meta.ParseWarnings, "未能识别模型的 COMSOL 版本号")
	}

	return meta, nil
}

func readZipText(f *zip.File, limit int64) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, limit))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func extractComsolVersion(raw string) string {
	// Typical format: "1979:COMSOL 6.3.0.290" or "COMSOL Multiphysics 6.3.0.290"
	s := strings.TrimSpace(raw)
	if idx := strings.Index(strings.ToUpper(s), "COMSOL"); idx >= 0 {
		rest := strings.TrimSpace(s[idx+len("COMSOL"):])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "Multiphysics"))
		fields := strings.Fields(rest)
		if len(fields) > 0 {
			return fields[0]
		}
	}
	// Fallback: look for first token starting with a digit and containing '.'
	for _, tok := range strings.Fields(strings.ReplaceAll(s, ":", " ")) {
		if len(tok) > 0 && tok[0] >= '0' && tok[0] <= '9' && strings.Contains(tok, ".") {
			return tok
		}
	}
	return ""
}

func parseModelInfoXML(f *zip.File, meta *ModelMetadata) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	physicsSeen := make(map[string]struct{})
	licenseSeen := make(map[string]struct{})
	for _, l := range meta.UsedLicenses {
		licenseSeen[l] = struct{}{}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		name := strings.ToLower(se.Name.Local)
		attrs := attrMap(se.Attr)

		switch name {
		case "modelinfo":
			if meta.ComsolVersion == "" {
				if v := attrs["comsolversion"]; v != "" {
					meta.ComsolVersion = extractComsolVersion(v)
					if meta.ComsolVersion == "" {
						meta.ComsolVersion = strings.TrimSpace(v)
					}
				}
			}
		case "physicsinfo", "physics":
			label := firstNonEmpty(attrs["name"], attrs["label"], attrs["type"], attrs["tag"])
			if label != "" {
				if _, ok := physicsSeen[label]; !ok {
					physicsSeen[label] = struct{}{}
					meta.PhysicsModules = append(meta.PhysicsModules, label)
				}
			}
		case "licenseinfo", "license":
			label := firstNonEmpty(attrs["name"], attrs["product"], attrs["tag"])
			if label != "" {
				if _, ok := licenseSeen[label]; !ok {
					licenseSeen[label] = struct{}{}
					meta.UsedLicenses = append(meta.UsedLicenses, label)
				}
			}
		}
	}
	return nil
}

func parseDModelStudies(f *zip.File) ([]StudyInfo, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var studies []StudyInfo
	var currentStudy *StudyInfo
	studyDepth := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return studies, err
		}

		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			if currentStudy != nil {
				studyDepth++
				if local == "StudyFeature" {
					attrs := attrMap(t.Attr)
					step := StudyStep{
						Op:   attrs["op"],
						Tag:  attrs["tag"],
						Name: attrs["name"],
					}
					if step.Name == "" {
						step.Name = firstNonEmpty(step.Op, step.Tag)
					}
					currentStudy.Steps = append(currentStudy.Steps, step)
				}
			} else if local == "Study" {
				attrs := attrMap(t.Attr)
				tag := attrs["tag"]
				if tag != "" {
					name := attrs["name"]
					if name == "" {
						name = tag
					}
					studies = append(studies, StudyInfo{
						Tag:   tag,
						Name:  name,
						Steps: []StudyStep{},
					})
					currentStudy = &studies[len(studies)-1]
					studyDepth = 1
				}
			}
		case xml.EndElement:
			if currentStudy != nil {
				studyDepth--
				if studyDepth <= 0 {
					currentStudy = nil
					studyDepth = 0
				}
			}
		}
	}
	return studies, nil
}

func attrMap(attrs []xml.Attr) map[string]string {
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[strings.ToLower(a.Name.Local)] = strings.TrimSpace(a.Value)
	}
	return m
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// CheckVersionCompatibility compares model COMSOL version against workstation COMSOL version.
func CheckVersionCompatibility(modelVer, serverVer string) VersionCheck {
	mv := parseVersionTuple(modelVer)
	sv := parseVersionTuple(serverVer)
	if len(mv) < 2 || len(sv) < 2 {
		return VersionCheck{
			Status:  "unknown",
			Message: "未获取完整版本信息，请确认模型与工作站 COMSOL 版本兼容",
		}
	}

	if strings.TrimSpace(modelVer) == strings.TrimSpace(serverVer) {
		return VersionCheck{
			Status:  "match",
			Message: fmt.Sprintf("版本完全一致（%s）", modelVer),
		}
	}

	// Compare major.minor
	if mv[0] > sv[0] || (mv[0] == sv[0] && mv[1] > sv[1]) {
		return VersionCheck{
			Status:  "incompatible",
			Message: fmt.Sprintf("模型版本 (%s) 高于工作站版本 (%s)，COMSOL 无法向下兼容打开高版本模型", modelVer, serverVer),
		}
	}

	if mv[0] == sv[0] && mv[1] == sv[1] {
		return VersionCheck{
			Status:  "compatible",
			Message: fmt.Sprintf("主版本一致（模型 %s / 工作站 %s），可正常求解", modelVer, serverVer),
		}
	}

	return VersionCheck{
		Status:  "compatible",
		Message: fmt.Sprintf("旧版本模型 (%s) 将在工作站 COMSOL %s 中升级求解", modelVer, serverVer),
	}
}

func parseVersionTuple(v string) []int {
	v = extractComsolVersion(v)
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}
