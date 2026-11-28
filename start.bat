@echo off
rem 控制台切 UTF-8，否则本文件里的中文在 GBK 终端下是乱码。
chcp 65001 >nul 2>&1
rem ARTEX Trace 守护启动脚本（Windows）
rem
rem 用法：
rem   start.bat                  前台运行（Ctrl-C 停止）
rem   start.bat -addr :9000      额外参数原样透传给 artex
rem
rem 它只做一件事：把 artex.exe 跑起来，进程退出后按退出码决定要不要再拉起。
rem
rem   0      用户正常停止     -> 退出循环
rem   75     程序请求重启     -> 立刻重跑（页面点了"一键更新"或"回滚"）
rem   其他   崩溃             -> 退避重跑，最多 3 次，然后保留错误码退出
rem
rem 下载、SHA256 校验、换装都不在这里，全部由 artex 自己在启动时完成
rem （selfupdate 包）。脚本保持傻瓜化，详见 start.sh 顶部的说明。

rem 禁用延迟展开，避免路径和参数中的感叹号被 cmd 吞掉。
setlocal DisableDelayedExpansion
cd /d "%~dp0"
if errorlevel 1 exit /b 1

set "BIN=artex.exe"
if not exist "%BIN%" (
	echo [artex] 找不到可执行文件 %BIN% 1>&2
	exit /b 1
)

set "RESTART_CODE=75"
set "MAX_RESTARTS=3"
set /a delay=1
set /a crashes=0

:loop
"%BIN%" %*
set "code=%ERRORLEVEL%"

if "%code%"=="0" (
	echo [artex] 正常退出
	exit /b 0
)

if "%code%"=="%RESTART_CODE%" (
	rem 更新/回滚已就绪：重跑后 artex 会在启动时完成换装。
	echo [artex] 请求重启（应用新版本）…
	set /a delay=1
	set /a crashes=0
	goto loop
)

if %crashes% geq %MAX_RESTARTS% (
	echo [ARTEX Trace] 连续启动失败，停止自动重启，请检查上方错误。退出码：%code% 1>&2
	exit /b %code%
)
set /a crashes+=1
echo [ARTEX Trace] 异常退出 ^(code=%code%^)，%delay%s 后重启 ^(%crashes%/%MAX_RESTARTS%^) 1>&2
rem timeout 在被重定向的控制台里会失败，用 ping 兜底。
set /a pings=delay+1
ping -n %pings% 127.0.0.1 >nul 2>&1
set /a delay*=2
goto loop
