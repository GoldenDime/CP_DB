param(
    [string]$Root = (Join-Path $PSScriptRoot '..\dist'),
    [int]$Port = 8174,
    [switch]$OpenBrowser
)
$ErrorActionPreference = 'Stop'
$resolvedRoot = [IO.Path]::GetFullPath($Root)
if (-not (Test-Path -LiteralPath (Join-Path $resolvedRoot 'index.html'))) {
    throw 'No built application found in dist. Build wasmJsBrowserDistribution first.'
}
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
try { $listener.Start() } catch {
    Write-Host "Port $Port is in use. Close the previous demo window or use another -Port."
    throw
}
$url = "http://127.0.0.1:$Port/"
Write-Host "MAI Points demo: $url"
Write-Host 'Keep this window open. Press Ctrl+C to stop.'
if ($OpenBrowser) { Start-Process $url }
$mime = @{'.html'='text/html; charset=utf-8';'.js'='application/javascript; charset=utf-8';'.mjs'='application/javascript; charset=utf-8';'.wasm'='application/wasm';'.css'='text/css; charset=utf-8';'.json'='application/json';'.png'='image/png';'.svg'='image/svg+xml';'.woff2'='font/woff2';'.ttf'='font/ttf';'.map'='application/json'}
try {
    while ($true) {
        $client = $listener.AcceptTcpClient()
        try {
            $stream=$client.GetStream();$stream.ReadTimeout=5000
            $buffer=[byte[]]::new(16384);$count=0
            do {
                $read=$stream.Read($buffer,$count,$buffer.Length-$count)
                if($read -eq 0){break};$count+=$read
                $request=[Text.Encoding]::ASCII.GetString($buffer,0,$count)
            } while(-not $request.Contains("`r`n`r`n") -and $count -lt $buffer.Length)
            $parts=$request.Split("`r`n")[0].Split(' ')
            $method=$parts[0];$relative=[Uri]::UnescapeDataString($parts[1].Split('?')[0]).TrimStart('/')
            if($relative -eq ''){$relative='index.html'}
            $file=[IO.Path]::GetFullPath((Join-Path $resolvedRoot $relative))
            $allowed=$file.StartsWith($resolvedRoot+[IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase)
            $status='200 OK';$contentType=$mime[[IO.Path]::GetExtension($file)]
            if(-not $contentType){$contentType='application/octet-stream'}
            if($method -notin @('GET','HEAD')){$status='405 Method Not Allowed';$body=[Text.Encoding]::UTF8.GetBytes('Method not allowed')}
            elseif(-not $allowed -or -not (Test-Path -LiteralPath $file -PathType Leaf)){$status='404 Not Found';$body=[Text.Encoding]::UTF8.GetBytes('Not found')}
            else{$body=[IO.File]::ReadAllBytes($file)}
            $header="HTTP/1.1 $status`r`nContent-Type: $contentType`r`nContent-Length: $($body.Length)`r`nCache-Control: no-cache`r`nX-MAI-Demo: kotlin-wasm`r`nConnection: close`r`n`r`n"
            $bytes=[Text.Encoding]::ASCII.GetBytes($header);$stream.Write($bytes,0,$bytes.Length)
            if($method -ne 'HEAD'){$stream.Write($body,0,$body.Length)}
            $stream.Flush()
        } catch { Write-Verbose $_.Exception.Message } finally { $client.Dispose() }
    }
} finally { $listener.Stop() }
