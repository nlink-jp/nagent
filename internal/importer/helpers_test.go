package importer

import "github.com/nlink-jp/toml"

func tomlDecode(text string, v any) (toml.MetaData, error) { return toml.Decode(text, v) }
