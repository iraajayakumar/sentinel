# Generates a dev CA, gateway server cert, and one client cert per simulated OEM cloud.
# Requires openssl (ships with Git for Windows: C:\Program Files\Git\usr\bin\openssl.exe).
$ErrorActionPreference = "Stop"
$ssl = "openssl"; if (-not (Get-Command openssl -ErrorAction SilentlyContinue)) { $ssl = "C:\Program Files\Git\usr\bin\openssl.exe" }
$d = "infra/secrets"; New-Item -ItemType Directory -Force $d | Out-Null
& $ssl req -x509 -newkey rsa:4096 -nodes -keyout "$d/ca.key" -out "$d/ca.crt" -days 30 -subj "/CN=Sentinel Dev CA"
& $ssl req -newkey rsa:2048 -nodes -keyout "$d/gateway.key" -out "$d/gateway.csr" -subj "/CN=gateway" -addext "subjectAltName=DNS:gateway,DNS:localhost,IP:127.0.0.1"
& $ssl x509 -req -in "$d/gateway.csr" -CA "$d/ca.crt" -CAkey "$d/ca.key" -CAcreateserial -out "$d/gateway.crt" -days 30 -copy_extensions copy
foreach ($oem in "oem-alpha","oem-beta","oem-gamma") {
  & $ssl req -newkey rsa:2048 -nodes -keyout "$d/$oem.key" -out "$d/$oem.csr" -subj "/CN=$oem"
  & $ssl x509 -req -in "$d/$oem.csr" -CA "$d/ca.crt" -CAkey "$d/ca.key" -CAcreateserial -out "$d/$oem.crt" -days 30
}
# JWT signing keys (RS256)
& $ssl genrsa -out "$d/jwt_private.pem" 2048
& $ssl rsa -in "$d/jwt_private.pem" -pubout -out "$d/jwt_public.pem"
Write-Host "Certs and JWT keys written to $d (gitignored)."
