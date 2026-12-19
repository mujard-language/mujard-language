# telemetry-verify.ps1 - capture MUJARD-APP-1 telemetry from a board over USB serial.
#
# Sends "who" then "telemetry on pins,adc,event 250", logs every received line with an
# elapsed-millisecond timestamp to the console and to -Log. Ctrl+C stops it and turns
# telemetry off before closing the port.
#
#   .\telemetry-verify.ps1 -Port COM5
#   .\telemetry-verify.ps1 -Port COM5 -Log nano-run.txt -Seconds 60
param(
    [Parameter(Mandatory = $true)][string]$Port,
    [int]$Baud = 115200,
    [string]$Log = "telemetry-verify.log",
    [int]$Seconds = 0        # 0 = run until Ctrl+C
)

$ErrorActionPreference = 'Stop'
$port = New-Object System.IO.Ports.SerialPort
$port.PortName = $Port
$port.BaudRate = $Baud
$port.Parity = [System.IO.Ports.Parity]::None
$port.DataBits = 8
$port.StopBits = [System.IO.Ports.StopBits]::One
$port.ReadTimeout = 200
$port.NewLine = "`n"
$port.Open()
$port.DiscardInBuffer()
$port.DiscardOutBuffer()

$sw = [System.Diagnostics.Stopwatch]::StartNew()
$log = [System.IO.StreamWriter]::new($Log, $false)
$log.AutoFlush = $true
$buf = ''

function Send-M1([string]$line) {
    # \x1F "M1 " <line> \n - the app protocol's line framing (docs/lang/MUJARD_APP_PROTOCOL.md)
    $bytes = [byte[]](0x1F, 0x4D, 0x31, 0x20) + [Text.Encoding]::ASCII.GetBytes("$line`n")
    $port.Write($bytes, 0, $bytes.Length)
    $log.WriteLine(("{0,9} ms  >> {1}" -f $sw.ElapsedMilliseconds, $line))
    Write-Host (">> {0}" -f $line)
}

try {
    Send-M1 'who'
    Start-Sleep -Milliseconds 500
    Send-M1 'telemetry	on	pins,adc,event	250'
    $deadline = if ($Seconds -gt 0) { $sw.ElapsedMilliseconds + ($Seconds * 1000) } else { [long]::MaxValue }
    while ($sw.ElapsedMilliseconds -lt $deadline) {
        try { $chunk = $port.ReadExisting() } catch { $chunk = '' }
        if ($chunk) {
            foreach ($c in $chunk.ToCharArray()) {
                if ($c -eq "`n") {
                    $log.WriteLine(("{0,9} ms  << {1}" -f $sw.ElapsedMilliseconds, $buf))
                    Write-Host ("<< {0}" -f $buf)
                    $buf = ''
                } elseif ($c -ne "`r") { $buf += $c }
            }
        } else { Start-Sleep -Milliseconds 20 }
    }
} finally {
    try { Send-M1 'telemetry	off	none	0' } catch {}
    Start-Sleep -Milliseconds 300
    $port.Close()
    $port.Dispose()
    $log.Close()
    Write-Host "Log written to $Log"
}
