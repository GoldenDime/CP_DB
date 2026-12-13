$ErrorActionPreference='Stop'
$projectRoot=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$buildRoot=Join-Path $projectRoot 'build\dist\wasmJs\productionExecutable'
if(-not(Test-Path -LiteralPath (Join-Path $buildRoot 'index.html'))){throw 'Production build is missing'}
$destination=Join-Path $projectRoot 'dist'
New-Item -ItemType Directory -Path $destination -Force | Out-Null
Get-ChildItem -LiteralPath $destination -File | Where-Object { -not (Test-Path -LiteralPath (Join-Path $buildRoot $_.Name)) } | ForEach-Object { Remove-Item -LiteralPath $_.FullName -Force }
Copy-Item -LiteralPath (Join-Path $buildRoot 'index.html') -Destination $destination -Force
Get-ChildItem -LiteralPath $buildRoot | Where-Object Name -ne 'index.html' | Copy-Item -Destination $destination -Recurse -Force
Write-Host "Distribution copied to $destination"
