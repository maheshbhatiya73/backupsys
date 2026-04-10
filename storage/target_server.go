package storage

type TargetServer struct {
	Name       string
	Host       string
	OSType     string
	Port       int
	Username   string
	PasswordEnc string
	TargetPath string
}
