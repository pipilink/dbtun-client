package region

import "os"

func readRepo(p string) ([]byte, error) { return os.ReadFile(p) }
