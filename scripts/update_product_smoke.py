"""Exercise unmodified CI packages through staging, shutdown, replacement and restart."""
import argparse
import hashlib
import json
import os
import pathlib
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request

from native_checks import ROOT, database, run
from platform_smoke import capture, wait_until


def digest(path):
    with path.open('rb') as source:
        return hashlib.file_digest(source, 'sha256').hexdigest()


def api(origin, path, payload=None, token=None):
    headers = {'Content-Type': 'application/json'}
    if token:
        headers['Authorization'] = 'Bearer ' + token
    request = urllib.request.Request(origin + path, data=None if payload is None else json.dumps(payload).encode(), headers=headers)
    with urllib.request.urlopen(request, timeout=3) as response:
        return json.load(response)


def process_ids(binary):
    if sys.platform == 'win32':
        expression = "$p='" + str(binary).replace("'", "''") + "'; Get-Process -Name artex* -ErrorAction Stop | Where-Object {$_.Path -eq $p} | ForEach-Object {$_.Id}"
        output = subprocess.check_output(['powershell', '-NoProfile', '-Command', expression], text=True)
        return [int(value) for value in output.split()]
    result = []
    for entry in pathlib.Path('/proc').iterdir():
        if entry.name.isdigit():
            try:
                if (entry / 'exe').resolve() == binary:
                    result.append(int(entry.name))
            except OSError:
                pass
    return result


def stop_product(binary, desktop):
    for pid in process_ids(binary):
        if desktop:
            run('powershell', '-NoProfile', '-Command', f'$p=Get-Process -Id {pid}; if (!$p.CloseMainWindow()) {{ throw "No product window" }}')
        elif sys.platform == 'win32':
            # Windows server has no console input on CI; termination occurs only
            # after the confirmed update and database assertions are complete.
            run('taskkill', '/PID', pid, '/F')
        else:
            os.kill(pid, signal.SIGTERM)
    wait_until(lambda: not process_ids(binary), seconds=30)


def database_environment(environment, data, desktop):
    result = dict(environment)
    if desktop:
        state = json.loads((data / 'portable-postgres' / 'cluster.json').read_text(encoding='utf-8'))
        password = urllib.parse.quote(state['password'], safe='')
        result['ARTEX_PG_DSN'] = f"postgres://artex:{password}@127.0.0.1:{state['port']}/artex?sslmode=disable"
    return result


def sql(environment, statement):
    suffix = '.exe' if sys.platform == 'win32' else ''
    parsed = urllib.parse.urlparse(environment['ARTEX_PG_DSN'])
    env = dict(environment, PGPASSWORD=urllib.parse.unquote(parsed.password or ''))
    return subprocess.check_output([
        str(pathlib.Path(environment['ARTEX_TEST_PG_BIN']) / ('psql' + suffix)),
        '-X', '-At', '-v', 'ON_ERROR_STOP=1', '-h', parsed.hostname,
        '-p', str(parsed.port), '-U', urllib.parse.unquote(parsed.username),
        '-d', parsed.path.lstrip('/'), '-c', statement,
    ], env=env, text=True).strip()


def exercise(kind, driver, environment, evidence):
    system = 'windows' if sys.platform == 'win32' else 'linux'
    name = lambda version: f'artex-{version}-{kind}-{system}-amd64'
    receipt = json.loads((ROOT / 'dist' / (name('v0.5.3') + '.build.json')).read_text(encoding='utf-8'))
    install = pathlib.Path(receipt['package_staging_path']).resolve()
    binary = install / ('artex.exe' if sys.platform == 'win32' else 'artex')
    candidate = json.loads((ROOT / 'dist' / (name('v0.5.4') + '.build.json')).read_text(encoding='utf-8'))
    archive = ROOT / 'dist' / candidate['package']
    desktop = kind == 'desktop'
    evidence.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='update-product-', dir=os.environ['RUNNER_TEMP']) as temporary:
        temporary = pathlib.Path(temporary)
        stage = temporary / 'stage'
        stage.mkdir()
        stage_driver = stage / binary.name
        shutil.copy2(driver, stage_driver)
        run(stage_driver, '-test.run=^TestAutomaticUpdateStageProduct$', '-test.v',
            env=dict(environment, ARTEX_UPDATE_PRODUCT_ARCHIVE=str(archive), ARTEX_UPDATE_PRODUCT_DELIVERY=kind), timeout=180)
        for item in stage.iterdir():
            if item != stage_driver:
                shutil.move(str(item), install / item.name)
        data = temporary / 'user-data'
        (data / 'workspace').mkdir(parents=True)
        (data / 'workspace' / 'evidence.txt').write_text('user evidence survives update', encoding='utf-8')
        configuration = install / 'config.json'
        configuration.write_text('{"update_test_sentinel":"preserved"}\n', encoding='utf-8')
        keep = {configuration: digest(configuration), data / 'workspace' / 'evidence.txt': digest(data / 'workspace' / 'evidence.txt')}
        runtime_files = ['pgsql/bin/postgres.exe', 'runtime/webview2/msedgewebview2.exe'] if desktop else []
        for relative in runtime_files:
            path = install / relative
            if not path.is_file():
                raise ValueError(f'Packaged runtime missing: {relative}')
            keep[path] = digest(path)
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            port = listener.getsockname()[1]
        arguments = [str(binary), '-data', str(data), '-proxy', '']
        if not desktop:
            arguments += ['-server', '-addr', f'127.0.0.1:{port}']
        env = dict(environment)
        env.pop('ARTEX_CONFIG', None)
        if desktop:
            env.pop('ARTEX_PG_DSN', None)
        old_pid = None
        try:
            with (evidence / 'product.log').open('w', encoding='utf-8') as log:
                old = subprocess.Popen(arguments, cwd=install, env=env, stdout=log, stderr=subprocess.STDOUT)
                old_pid = old.pid
                def ready(version):
                    nonlocal port
                    if desktop:
                        port = json.loads((data / 'desktop.json').read_text(encoding='utf-8'))['port']
                    return api(f'http://127.0.0.1:{port}', '/api/health').get('version') == version
                wait_until(lambda: ready('v0.5.3'), seconds=120)
                origin = f'http://127.0.0.1:{port}'
                database_env = database_environment(environment, data, desktop)
                sql(database_env, "CREATE TABLE update_lifecycle_probe (value TEXT); INSERT INTO update_lifecycle_probe VALUES ('original task evidence');")
                token = None
                if desktop:
                    run('pwsh', '-NoProfile', '-File', ROOT / 'scripts/windows_update_ui.ps1', '-ProcessId', old.pid, '-Action', 'navigate', '-Evidence', evidence / 'accessibility.txt', timeout=75)
                    time.sleep(3)
                    capture(evidence / 'before-update.png', old.pid)
                    run('pwsh', '-NoProfile', '-File', ROOT / 'scripts/windows_update_ui.ps1', '-ProcessId', old.pid, '-Action', 'restart', '-Evidence', evidence / 'accessibility.txt', timeout=75)
                else:
                    token = api(origin, '/api/auth/init', {'password': 'isolated-update-fixture-password'})['token']
                    progress = api(origin, '/api/update/check', token=token)['progress']
                    if progress['phase'] != 'staged':
                        raise ValueError(f'Product did not recover staged update: {progress}')
                    api(origin, '/api/update/restart', {}, token)
                if old.wait(timeout=60) != 0:
                    raise ValueError('Old product did not shut down cleanly')
                wait_until(lambda: ready('v0.5.4'), seconds=120)
                wait_until(lambda: not (install / 'artex.upgrade.json').exists(), seconds=60)
                new_pids = process_ids(binary)
                if len(new_pids) != 1 or new_pids[0] == old_pid:
                    raise ValueError(f'New product process is not independent: {new_pids}')
                if desktop:
                    capture(evidence / 'after-update.png', new_pids[0])
                else:
                    api(origin, '/api/settings', token=token)
                database_env = database_environment(environment, data, desktop)
                if sql(database_env, 'SELECT value FROM update_lifecycle_probe;') != 'original task evidence':
                    raise ValueError('Database content was not retained')
                for path, checksum in keep.items():
                    if digest(path) != checksum:
                        raise ValueError(f'User or runtime file changed: {path.name}')
                new_manifest = json.loads((install / 'update-manifest.json').read_text(encoding='utf-8'))
                expected = next(item['sha256'] for item in new_manifest['files'] if item['path'] == binary.name)
                if digest(binary) != expected or new_manifest['version'] != 'v0.5.4':
                    raise ValueError('Installed executable differs from the unmodified candidate')
                if desktop:
                    persisted_log = (data / 'logs' / 'desktop.log').read_text(encoding='utf-8')
                    if persisted_log.count('stage=desktop.navigation status=requested') < 2:
                        raise ValueError('Both product starts must persist startup phases in desktop.log')
                result = {'delivery': kind, 'system': system, 'old_pid': old_pid, 'new_pid': new_pids[0],
                          'old_version': 'v0.5.3', 'new_version': 'v0.5.4', 'unmodified_binary': True,
                          'database_retained': True, 'configuration_retained': True, 'user_evidence_retained': True,
                          'runtimes_retained': desktop, 'restart_via': 'native-accessibility' if desktop else 'authenticated-api',
                          'release_network': 'offline fixture, no public release created'}
                (evidence / 'result.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
        finally:
            try:
                stop_product(binary, desktop)
            finally:
                if desktop:
                    startup_log = data / 'logs' / 'desktop.log'
                    if startup_log.is_file():
                        stages = [line for line in startup_log.read_text(encoding='utf-8').splitlines() if '[startup]' in line]
                        (evidence / 'startup.log').write_text('\n'.join(stages) + '\n', encoding='utf-8')
                if old_pid is not None:
                    old.wait(timeout=30)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--driver', required=True, type=pathlib.Path)
    arguments = parser.parse_args()
    evidence = ROOT / 'dist' / 'update-product-evidence'
    evidence.mkdir(parents=True, exist_ok=True)
    for kind in (['web', 'desktop'] if sys.platform == 'win32' else ['web']):
        with database() as environment:
            exercise(kind, arguments.driver.resolve(), environment, evidence / kind)


if __name__ == '__main__':
    main()
