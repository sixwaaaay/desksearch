param(
  [Parameter(Mandatory)][ValidatePattern('^ghcr\.io/sixwaaaay/desksearch@sha256:[0-9a-f]{64}$')][string]$Image,
  [ValidatePattern('^[a-zA-Z0-9_.@-]+$')][string]$Target = 'ubuntu@oracle'
)
$ErrorActionPreference = 'Stop'
if (-not $IsWindows) { throw 'This helper uses Windows DPAPI; use docs/kubernetes.md on other systems.' }
if (-not $env:TAVILY_API_KEY) { throw 'Inject TAVILY_API_KEY into this process, never a command-line argument.' }
$root = Split-Path $PSScriptRoot -Parent
$privateDir = Join-Path $root '.testdata'
New-Item -ItemType Directory -Path $privateDir -Force | Out-Null

function Get-DeploymentCredential([string]$Name, [string]$Username) {
  $path = Join-Path $privateDir "$Name.clixml"
  if (Test-Path -LiteralPath $path) { return Import-Clixml -LiteralPath $path }
  $password = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(24)).ToLower()
  $credential = [PSCredential]::new($Username, (ConvertTo-SecureString $password -AsPlainText -Force))
  $credential | Export-Clixml -LiteralPath $path
  return $credential
}
function Invoke-Kubectl([string]$Command, [string]$Data = '') {
  if ($Data) { $Data | & ssh -T -o BatchMode=yes $Target "sudo -n kubectl $Command" }
  else { & ssh -T -o BatchMode=yes $Target "sudo -n kubectl $Command" }
  if ($LASTEXITCODE -ne 0) { throw "Remote kubectl failed: $Command" }
}
function Set-Secret([string]$Name, [hashtable]$Values) {
  # Server-side apply avoids copying secret values to last-applied annotations.
  $document = @{apiVersion='v1';kind='Secret';metadata=@{name=$Name;namespace='desksearch'};type='Opaque';stringData=$Values}
  Invoke-Kubectl 'apply --server-side --field-manager=desksearch-deploy -f -' ($document | ConvertTo-Json -Depth 6 -Compress)
}
function Read-Manifest([string]$Name) {
  return (Get-Content -LiteralPath (Join-Path $root "deploy/kubernetes/$Name.yaml") -Raw).Replace('ghcr.io/sixwaaaay/desksearch:1.0.0', $Image)
}

$database = Get-DeploymentCredential 'production-database' 'desksearch'
$admin = Get-DeploymentCredential 'production-admin' 'admin@desksearch.local'
Invoke-Kubectl 'apply -f -' (Read-Manifest 'base')
Set-Secret 'desksearch-postgres' @{POSTGRES_PASSWORD=$database.GetNetworkCredential().Password}
Set-Secret 'desksearch-app' @{
  DATABASE_URL="postgres://desksearch:$($database.GetNetworkCredential().Password)@postgres:5432/desksearch?sslmode=disable"
  TAVILY_API_KEY=$env:TAVILY_API_KEY
}
Invoke-Kubectl '-n desksearch rollout status statefulset/postgres --timeout=180s'
Invoke-Kubectl 'apply -f -' (Read-Manifest 'migrate')
Invoke-Kubectl '-n desksearch wait --for=condition=complete job/desksearch-migrate-v1-0-0 --timeout=180s'

Set-Secret 'desksearch-bootstrap' @{ADMIN_EMAIL=$admin.UserName;ADMIN_PASSWORD=$admin.GetNetworkCredential().Password}
$bootstrap = (Read-Manifest 'migrate').Replace('desksearch-migrate-v1-0-0', 'desksearch-bootstrap-v1-0-0').Replace('args: [migrate]', 'args: [bootstrap-admin]').Replace('- secretRef: { name: desksearch-app }', "- secretRef: { name: desksearch-app }`n            - secretRef: { name: desksearch-bootstrap }")
Invoke-Kubectl 'apply -f -' $bootstrap
Invoke-Kubectl '-n desksearch wait --for=condition=complete job/desksearch-bootstrap-v1-0-0 --timeout=180s'
Invoke-Kubectl '-n desksearch delete secret desksearch-bootstrap'
Invoke-Kubectl 'apply -f -' (Read-Manifest 'app')
Invoke-Kubectl '-n desksearch rollout status deployment/desksearch --timeout=180s'
Write-Output 'Deployment ready. Admin credential is DPAPI-encrypted in .testdata/production-admin.clixml; temporary bootstrap Secret removed.'
