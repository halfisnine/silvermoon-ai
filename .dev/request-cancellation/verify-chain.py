import argparse, datetime, hashlib, http.client, http.server, json, os, select, socket, sqlite3
import subprocess, threading, time, urllib.request, uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
parser = argparse.ArgumentParser(description='Isolated real HTTP cancellation and completion regression; local mock supplier only.')
parser.add_argument('--silvermoon-binary', required=True, type=Path)
parser.add_argument('--prismgate-binary', required=True, type=Path)
parser.add_argument('--output', required=True, type=Path)
args = parser.parse_args()
DIR = args.output.resolve()
DIR.mkdir(parents=True, exist_ok=True)
SM_BINARY = args.silvermoon_binary.resolve()
PG_BINARY = args.prismgate_binary.resolve()
RUN = uuid.uuid4().hex[:10]
NET = 'cancel-e2e-' + RUN
CONTAINER = NET + '-silvermoon'
ADMIN = 'local-e2e-admin-' + 'a' * 40
UPSTREAM = 'local-e2e-upstream-' + 'b' * 40
CLIENT = 'locale2eclient' + 'c' * 35
MODEL = 'local-cancellation-check'
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
cases = {}
processes = []
files = []
provider = None
result = {'run': RUN, 'paid_supplier_calls': 0, 'production_changes': 0, 'cases': []}

def docker(*args):
    r = subprocess.run(['docker', *args], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise RuntimeError('docker command failed: ' + args[0] + ': ' + r.stderr[-1200:])
    return r.stdout.strip()

def freeport(host='127.0.0.1'):
    with socket.socket() as s:
        s.bind((host, 0))
        return s.getsockname()[1]

def request(url, body=None, auth=None):
    headers = {'Content-Type': 'application/json'}
    if auth: headers['Authorization'] = 'Bearer ' + auth
    req = urllib.request.Request(url, data=json.dumps(body).encode() if body is not None else None, headers=headers)
    with opener.open(req, timeout=10) as response:
        return json.load(response)

def wait_ready(url, seconds=35):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            request(url)
            return
        except Exception:
            time.sleep(.1)
    raise RuntimeError('startup did not become ready: ' + url)

class Provider(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *_): pass
    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get('Content-Length', '0')))
        body = json.loads(raw)
        case = body['messages'][0]['content']
        state = cases[case]
        state['calls'] += 1
        state['entered_at'] = time.monotonic()
        state['entered'].set()
        mode = state['mode']
        try:
            if mode == 'before_headers':
                if self.wait_disconnect(state, 15): return
                raise AssertionError('upstream was not canceled before delayed headers')
            if mode == 'heartbeat_cancel':
                self.headers_sse()
                self.wfile.write(b': PING\n\n'); self.wfile.flush()
                state['ping_sent'] = True
                if self.wait_disconnect(state, 15): return
                raise AssertionError('upstream was not canceled after heartbeat')
            if mode == 'during_stream':
                self.headers_sse()
                self.frame({'choices': [{'index': 0, 'delta': {'role': 'assistant'}, 'finish_reason': None}]})
                self.frame({'choices': [{'index': 0, 'delta': {'content': 'hello-local'}, 'finish_reason': None}]})
                self.frame({'choices': [{'index': 0, 'delta': {'content': ' next-local'}, 'finish_reason': None}]})
                if self.wait_disconnect(state, 15): return
                raise AssertionError('upstream was not canceled during generation')
            if mode == 'normal_heartbeat':
                self.headers_sse()
                for _ in range(5):
                    self.wfile.write(b': PING\n\n'); self.wfile.flush(); time.sleep(.2)
            else:
                time.sleep(1.2)
            if body.get('stream'):
                if mode != 'normal_heartbeat': self.headers_sse()
                self.frame({'choices': [{'index': 0, 'delta': {'content': 'hello-local'}, 'finish_reason': None}]})
                self.frame({'choices': [{'index': 0, 'delta': {}, 'finish_reason': 'stop'}], 'usage': {'prompt_tokens': 5, 'completion_tokens': 2, 'total_tokens': 7}})
                self.wfile.write(b'data: [DONE]\n\n'); self.wfile.flush()
            else:
                data = json.dumps({'id': 'chatcmpl-local', 'object': 'chat.completion', 'model': 'local-target', 'choices': [{'index': 0, 'message': {'role': 'assistant', 'content': 'hello-local'}, 'finish_reason': 'stop'}], 'usage': {'prompt_tokens': 5, 'completion_tokens': 2, 'total_tokens': 7}}).encode()
                self.send_response(200); self.send_header('Content-Type', 'application/json'); self.send_header('Content-Length', str(len(data))); self.end_headers(); self.wfile.write(data)
            state['completed'] = True
        except (BrokenPipeError, ConnectionResetError, OSError) as e:
            state['socket_error'] = type(e).__name__
            state['canceled_at'] = time.monotonic(); state['canceled'].set()
        except Exception as e:
            state['error'] = str(e)
        finally:
            self.close_connection = True
            state['finished'].set()
    def headers_sse(self):
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.send_header('Connection', 'close'); self.end_headers(); self.wfile.flush()
    def frame(self, payload):
        obj = {'id': 'chatcmpl-local', 'object': 'chat.completion.chunk', 'created': int(time.time()), 'model': 'local-target', **payload}
        self.wfile.write(('data: ' + json.dumps(obj) + '\n\n').encode()); self.wfile.flush()
    def wait_disconnect(self, state, timeout):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            ready, _, _ = select.select([self.connection], [], [], .05)
            if ready:
                try: data = self.connection.recv(1, socket.MSG_PEEK)
                except (ConnectionResetError, OSError): data = b''
                if not data:
                    state['canceled_at'] = time.monotonic(); state['canceled'].set(); return True
        return False

def sm_start(data, port, peer):
    docker('run', '-d', '--pull=never', '--name', CONTAINER, '--network', NET,
           '--cpus=1', '--memory=768m', '--memory-swap=768m',
           '--mount', f'type=bind,source={SM_BINARY},target=/app/new-api,readonly',
           '--mount', f'type=bind,source={data},target=/data',
           '-e', 'SQLITE_PATH=/data/check.db', '-e', 'SESSION_SECRET=local-e2e-session-' + RUN,
           '-e', 'CRYPTO_SECRET=local-e2e-crypto-' + RUN, '-e', 'NODE_TYPE=master',
           '-e', 'GOMAXPROCS=1', '-e', 'GOMEMLIMIT=600MiB', '-e', 'CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_ENABLED=false',
           '-e', 'STREAMING_TIMEOUT=30', '-e', 'TZ=Asia/Shanghai', '-e', 'REQUEST_DIAGNOSTIC_PEER_ORIGINS=' + peer,
           '--entrypoint', '/app/new-api', 'golang:1.26.10-bookworm@sha256:5de7c99eb78ca5e515a4c340235d0955ec5964a5071c492c15503d7c267da473', '--log-dir', '/data/logs')
    info = json.loads(docker('inspect', CONTAINER))[0]
    ip = next(iter(info['NetworkSettings']['Networks'].values()))['IPAddress']
    url = f'http://{ip}:3000'
    wait_ready(url + '/api/setup')
    return url

def sm_stop():
    try:
        logs = docker('logs', CONTAINER)
        (DIR / 'silvermoon.log').write_text(logs)
    finally:
        docker('rm', '-f', CONTAINER)

def read_diags(db, trace):
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        with sqlite3.connect(f'file:{db}?mode=ro', uri=True, timeout=1) as conn:
            rows = conn.execute('SELECT request_id,summary FROM request_diagnostic_records WHERE trace_id=?', (trace,)).fetchall()
        if rows: return [(rid, json.loads(s)) for rid,s in rows]
        time.sleep(.1)
    return []

def main():
    global provider
    result['silvermoon_binary_sha256'] = hashlib.sha256(SM_BINARY.read_bytes()).hexdigest()
    result['prismgate_binary_sha256'] = hashlib.sha256(PG_BINARY.read_bytes()).hexdigest()
    docker('network', 'create', '--internal', NET)
    net = json.loads(docker('network', 'inspect', NET))[0]
    host = net['IPAM']['Config'][0]['Gateway']
    provider = http.server.ThreadingHTTPServer((host, 0), Provider)
    provider.daemon_threads = True
    threading.Thread(target=provider.serve_forever, daemon=True).start()
    pg_port = freeport(host); sm_port = freeport()
    pg_url = f'http://{host}:{pg_port}'; sm_url = f'http://127.0.0.1:{sm_port}'
    pgdir = ROOT / '.dev/private' / ('dc-' + RUN); pgdir.mkdir(parents=True,exist_ok=True)
    config = {'server': {'listen': f'{host}:{pg_port}'}, 'auth': {'admin_key': ADMIN, 'upstream_keys': [{'id': 'upstream-a', 'value': UPSTREAM}, {'id': 'upstream-b', 'value': 'local-e2e-spare-' + 'd'*40}]}, 'storage': {'driver': 'sqlite', 'data_dir': str(pgdir / 'data')}}
    cfg = pgdir / 'config.json'; cfg.write_text(json.dumps(config)); cfg.chmod(0o600)
    log = (DIR / 'prismgate.log').open('w'); files.append(log)
    pg = subprocess.Popen([str(PG_BINARY), 'serve', '--config', str(cfg)], stdout=log, stderr=subprocess.STDOUT); processes.append(pg)
    wait_ready(pg_url + '/healthz')
    def api(path, data=None):
        response = request(pg_url + '/api/admin/live/' + path, data, ADMIN)
        assert 'data' in response, response
        return response['data']
    draft = api('draft')
    draft = api('channels', {'draft_revision': draft['revision'], 'name': 'local mock only', 'adapter': 'newapi', 'base_url': f'http://{host}:{provider.server_address[1]}', 'enabled': True, 'protocols': ['openai_chat'], 'timeouts': {}, 'error_rules': []})
    cid = draft['config']['channels'][-1]['id']
    api('keys/import', {'draft_revision': draft['revision'], 'channel_id': cid, 'format': 'single', 'content': 'fake-local-supplier-key'})
    draft = api('draft')
    api('models', {'draft_revision': draft['revision'], 'public_name': MODEL, 'channel_id': cid, 'protocols': ['openai_chat'], 'routing_strategy': 'round_robin', 'routes': [{'downstream_name': 'local-target', 'enabled': True, 'weight': 1}]})
    data = DIR / 'silvermoon' / RUN; data.mkdir(parents=True,exist_ok=True)
    sm_url = sm_start(data, sm_port, pg_url)
    setup = request(sm_url + '/api/setup', {'username': 'e2eadmin', 'password': 'LocalE2e-' + RUN + '!42', 'confirmPassword': 'LocalE2e-' + RUN + '!42'})
    assert setup.get('success'), setup
    sm_stop()
    db = data / 'check.db'
    with sqlite3.connect(db) as conn:
        uid = conn.execute('SELECT id FROM users WHERE username=?', ('e2eadmin',)).fetchone()[0]
        conn.execute('INSERT INTO tokens(user_id,key,status,name,created_time,accessed_time,expired_time,remain_quota,unlimited_quota,model_limits_enabled,model_limits,allow_ips,used_quota,"group",cross_group_retry,allow_user_quota_query) VALUES(?,?,1,?, ?,?,-1,10000000,1,0,?,?,0,?,0,0)', (uid,CLIENT,'local fixture',int(time.time()),int(time.time()),'','','default'))
        conn.execute('INSERT INTO channels(type,key,status,name,weight,created_time,base_url,models,"group",priority,auto_ban,other_info,setting,settings,channel_info) VALUES(1,?,1,?,1,?,?,?,?,0,0,?,?,?,?)', (UPSTREAM,'isolated Prism Gate',int(time.time()),pg_url,MODEL,'default','{}','{}','{}','{}'))
        channel = conn.execute('SELECT id FROM channels').fetchone()[0]
        conn.execute('INSERT INTO abilities("group",model,channel_id,enabled,priority,weight) VALUES(?,?,?,1,0,1)', ('default',MODEL,channel))
        for key,value in {'ModelRatio': json.dumps({MODEL:1}), 'CompletionRatio': json.dumps({MODEL:1}), 'RetryTimes': '2'}.items():
            conn.execute('INSERT OR REPLACE INTO options(key,value) VALUES(?,?)', (key,value))
        conn.commit()
    sm_url = sm_start(data, sm_port, pg_url)
    for name,mode,stream in [('cancel_before_headers_stream','before_headers',True),('cancel_before_headers_json','before_headers',False),('cancel_during_stream','during_stream',True),('cancel_after_heartbeat','heartbeat_cancel',True),('normal_slow_json','normal',False),('normal_slow_json_keepalive','normal',False),('normal_slow_stream','normal',True),('normal_heartbeat_stream','normal_heartbeat',True)]:
        state = {'mode': mode, 'calls': 0, 'entered': threading.Event(), 'canceled': threading.Event(), 'finished': threading.Event()}; cases[name] = state
        trace = 'e2e_' + RUN + '_' + name
        body = json.dumps({'model': MODEL, 'messages': [{'role': 'user', 'content': name}], 'stream': stream, 'stream_options': {'include_usage': True}}).encode()
        conn = http.client.HTTPConnection(urllib.parse.urlsplit(sm_url).hostname, 3000, timeout=10)
        started = time.monotonic()
        conn.request('POST','/v1/chat/completions',body,{'Content-Type':'application/json','Authorization':'Bearer sk-' + CLIENT,'X-Diagnostic-Trace-ID':trace})
        if not state['entered'].wait(8):
            response = conn.getresponse(); raise AssertionError(f'{name} failed before mock: {response.status} {response.read()[:800]!r}')
        cancel_case = mode in ('before_headers','during_stream','heartbeat_cancel')
        client_body = b''; status = None
        if mode == 'during_stream':
            response = conn.getresponse(); status = response.status
            while b'hello-local' not in client_body:
                line = response.readline()
                assert line, 'no content before cancellation'
                client_body += line
        elif not cancel_case:
            response = conn.getresponse(); status = response.status; client_body = response.read()
            assert status == 200 and b'hello-local' in client_body, (name,status,client_body[:600])
            if stream: assert b'[DONE]' in client_body
            else:
                assert json.loads(client_body)['usage'] == {'prompt_tokens': 5, 'completion_tokens': 2, 'total_tokens': 7}
        if cancel_case:
            time.sleep(.15)
            canceled_at = time.monotonic()
            assert conn.sock is not None
            conn.sock.shutdown(socket.SHUT_RDWR); conn.sock.close(); conn.close()
            assert state['canceled'].wait(3), name + ': supplier did not observe cancellation within 3 seconds'
            latency = (state['canceled_at'] - canceled_at) * 1000
            assert latency < 1500, (name,latency)
        else:
            if name != 'normal_slow_json_keepalive': conn.close()
            latency = None
            assert state['finished'].wait(2)
        diags = read_diags(db,trace)
        assert len(diags) == 1, (name,'missing/duplicate diagnostics')
        rid, diag = diags[0]
        assert diag['events'][-1]['name'] == 'finished'
        assert diag['events'][-1]['detail'] == diag['end_reason'], 'finished event disagrees with diagnostic result'
        deadline = time.monotonic() + 5
        while True:
            try:
                pg_diags = request(pg_url + '/api/admin/diagnostics/' + trace, auth=ADMIN)['data']
                assert pg_diags.get('records')
                break
            except Exception:
                if time.monotonic() > deadline: raise
                time.sleep(.1)
        pg_id = pg_diags['records'][0]['request_id']
        deadline = time.monotonic() + 5
        while True:
            try:
                pg_detail = request(pg_url + '/api/admin/logs/' + pg_id, auth=ADMIN)['data']
                break
            except Exception:
                if time.monotonic() > deadline: raise
                time.sleep(.1)
        assert state['calls'] == 1, (name,'unexpected repeated supplier call',state['calls'])
        if cancel_case:
            assert pg_detail['request']['reason'] == 'client_canceled', pg_detail['request']
            assert pg_detail['request']['attempts'] == 1
            assert diag['end_reason'] in ('client_gone','inbound_context_done','caller_write_failed'), diag['end_reason']
            if mode in ('during_stream','heartbeat_cancel'): assert diag['end_reason'] == 'client_gone', diag['end_reason']
        else:
            assert pg_detail['request']['result'] == 'success', pg_detail
            assert diag['terminal_seen'] and diag['usage_seen'], (name, 'missing terminal/usage facts')
        diagnostic_ok = cancel_case or diag['end_reason'] == 'success'
        if not diagnostic_ok:
            result.setdefault('findings', []).append({'case': name, 'issue': 'client received complete HTTP200 body and usage but Silvermoon diagnostic end_reason is ' + diag['end_reason'], 'request_id': rid})
        conn.close()
        with sqlite3.connect(f'file:{db}?mode=ro', uri=True) as sql:
            logs = sql.execute('SELECT request_id,type,prompt_tokens,completion_tokens,other FROM logs WHERE request_id=?', (rid,)).fetchall()
        case_result = {'case': name, 'passed': diagnostic_ok, 'stream': stream, 'http_status': status, 'client_received_local_text': b'hello-local' in client_body, 'supplier_calls': state['calls'], 'cancel_to_supplier_ms': round(latency,3) if latency is not None else None, 'silvermoon_request_id': rid, 'silvermoon_end_reason': diag['end_reason'], 'prismgate_request_id': pg_id, 'prismgate_result': pg_detail['request']['result'], 'elapsed_ms': round((time.monotonic()-started)*1000,3), 'billing_log_count': len(logs), 'inbound_cancel_observed': any(e['name'] == 'inbound_context_done' for e in diag['events'])}
        result['cases'].append(case_result)
        evidence = {'silvermoon': diag, 'prismgate': pg_diags, 'prismgate_detail': pg_detail, 'billing_logs': logs}
        artifact = DIR / (name + '.json'); artifact.write_text(json.dumps(evidence,ensure_ascii=False,indent=2)); artifact.chmod(0o600)
        print(json.dumps(case_result,ensure_ascii=False), flush=True)
    result['passed'] = all(c['passed'] for c in result['cases'])
    assert len(result['cases']) == 8 and result['passed'], 'one or more diagnostic/cancellation regressions failed'
    result['boundary'] = 'real client sockets -> full Silvermoon application using current preview binary and fresh SQLite -> full Prism Gate -> local HTTP mock; no Nginx, mobile app, paid provider or production database'

try:
    main()
except Exception as exc:
    result['passed'] = False; result['error'] = repr(exc)
    print('FAILED', repr(exc), flush=True)
    raise
finally:
    try: sm_stop()
    except Exception: pass
    for proc in processes:
        proc.terminate()
        try: proc.wait(timeout=5)
        except subprocess.TimeoutExpired: proc.kill(); proc.wait()
    if provider: provider.shutdown(); provider.server_close()
    for f in files: f.close()
    try: docker('network','rm',NET)
    except Exception: pass
    result['finished_at'] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    output = DIR / 'summary.json'; output.write_text(json.dumps(result,ensure_ascii=False,indent=2)); output.chmod(0o600)
