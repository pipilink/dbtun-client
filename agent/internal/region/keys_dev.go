//go:build devkeys

package region

import "embed"

// Ключи разработки — только в сборке с тегом devkeys (стенд, разработка), никогда в выпуске для клиента.
//
//go:embed keys/dev/*.json
var devEmbed embed.FS

func init() { devFS = devEmbed }
