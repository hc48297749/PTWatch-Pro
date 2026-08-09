Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$env:PTWATCH_DATA=Join-Path $PSScriptRoot 'data'
$exe=Join-Path $PSScriptRoot 'ptwatch.exe'
$proc=Start-Process $exe -WindowStyle Hidden -PassThru
Start-Sleep -Milliseconds 800
$icon=New-Object System.Windows.Forms.NotifyIcon
$icon.Icon=[System.Drawing.SystemIcons]::Information; $icon.Text='PTWatch Pro'; $icon.Visible=$true
$menu=New-Object System.Windows.Forms.ContextMenuStrip
$open=$menu.Items.Add('打开面板');$collect=$menu.Items.Add('立即采集');$status=$menu.Items.Add('查看状态');$exit=$menu.Items.Add('退出')
$open.Add_Click({Start-Process 'http://127.0.0.1:8000/'})
$collect.Add_Click({Start-Process $exe -ArgumentList 'collect' -WindowStyle Hidden -Wait; $icon.ShowBalloonTip(2500,'PTWatch Pro','采集任务完成',[System.Windows.Forms.ToolTipIcon]::Info)})
$status.Add_Click({try{$h=Invoke-RestMethod 'http://127.0.0.1:8000/health';$icon.ShowBalloonTip(2500,'PTWatch Pro',"运行正常 · v$($h.version)",[System.Windows.Forms.ToolTipIcon]::Info)}catch{$icon.ShowBalloonTip(2500,'PTWatch Pro','服务不可用',[System.Windows.Forms.ToolTipIcon]::Error)}})
$exit.Add_Click({if(!$proc.HasExited){Start-Process taskkill.exe -ArgumentList "/PID $($proc.Id)" -WindowStyle Hidden -Wait};$icon.Visible=$false;[System.Windows.Forms.Application]::Exit()})
$icon.ContextMenuStrip=$menu;$icon.Add_DoubleClick({Start-Process 'http://127.0.0.1:8000/'})
Start-Process 'http://127.0.0.1:8000/'
[System.Windows.Forms.Application]::Run();$icon.Dispose()
