package factory

import "io/fs"

type Origin string

const (
	OriginProgram Origin = "program"
	OriginFolder  Origin = "folder"
)

type Layers struct {
	Sources map[string]string
	Origins map[string]Origin
}

func ReadLayers(_ fs.FS, directory string) (Layers, error) {
	sources, err := readSources(directory)
	return Layers{Sources: sources}, err
}
