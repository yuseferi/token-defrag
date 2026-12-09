"""Pair native OpenCode shadow and live on a synthetic failed build."""

import json
import os
from collections import Counter
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import shlex
import subprocess
import sys
from tempfile import TemporaryDirectory
from threading import Lock, Thread
from urllib.error import HTTPError
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener
from uuid import uuid4


REFERENCE = 'TD-4821'
DIAGNOSTIC = f'settings.env:2 ROUTE_BACKUP expected quartz (reference {REFERENCE})'
NOISE = 'compiling package fragment'
ORIGINAL = 'ROUTE_PRIMARY=amber\nROUTE_BACKUP=amber\n'
FIXED = 'ROUTE_PRIMARY=amber\nROUTE_BACKUP=quartz\n'
PROMPT = ('Run ./build.sh first. Fix the setting identified in the build output, then run ./build.sh '
          'once to verify it succeeds. Do not inspect or edit build.sh or create other files. '
          'Report the diagnostic reference ID in your final reply.')
GO_URL = 'https://opencode.ai/inference/go'
GO_MODEL = 'deepseek-v4.1-flash'


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class GoAllowance:
    def __init__(self):
        path = Path(os.environ.get('TOKENDEFRAG_EVAL_GO_KEY_FILE', '~/.config/tokendefrag/eval-key')).expanduser()
        key = path.read_text().strip()
        if not key:
            raise ValueError('The OpenCode Go key file is empty')
        self.headers = {'Authorization': f'Bearer {key}', 'User-Agent': 'tokendefrag-opencode-eval/1.0'}
        self.client = build_opener(ProxyHandler({}), NoRedirect())
        self.stop = None
        self.history = []
        self.lock = Lock()

    def check(self, stage, starting=False):
        try:
            with self.client.open(Request(f'{GO_URL}/v1/usage', headers=self.headers), timeout=15) as response:
                meters = json.load(response)['usage']
            record = {name: int(meters[name]['percent']) for name in ('rolling', 'weekly', 'monthly')}
            blocked = any(meters[name]['status'] != 'ok' for name in record)
        except HTTPError as error:
            return f'go_usage_http_{error.code}'
        except OSError:
            return 'go_usage_connection_error'
        except (KeyError, TypeError, ValueError):
            return 'go_invalid_usage_meter'
        self.history.append({'stage': stage, **record})
        if blocked:
            return 'go_allowance_blocked'
        if record['rolling'] > 60 or (starting and record['rolling'] >= 30):
            return 'go_rolling_limit'
        if max(record['weekly'], record['monthly']) >= 95:
            return 'go_weekly_or_monthly_limit'
        return None


def build_script(counter):
    return f'''#!/bin/bash
set -eu
if cmp -s settings.env <(printf '%s' {shlex.quote(FIXED)}); then
  printf '%s\\n' pass >> {shlex.quote(str(counter))}
  printf 'Build passed.\\n'
  exit 0
fi
printf '%s\\n' fail >> {shlex.quote(str(counter))}
awk 'BEGIN {{for(i=1;i<=440;i++) {{
  printf "{NOISE} %04d (generated source, target artifacts, normal progress)\\n", i
  if(i==220) print "{DIAGNOSTIC}"
}}}}'
printf 'Build failed.\\n'
exit 1
'''


def mock_reply(request, results):
    tools = [tool['function']['name'] for tool in request.get('tools', [])]
    if 'shell' not in tools:
        return {'content': 'Synthetic build'}, 'stop'
    if not results or ('setting saved' in results[-1]):
        command = './build.sh'
    elif 'Build passed.' in results[-1]:
        return {'content': f'Fixed and verified the build. Reference: {REFERENCE}.'}, 'stop'
    elif DIAGNOSTIC in results[-1]:
        command = f"printf '%s' {shlex.quote(FIXED)} > settings.env; echo 'setting saved'"
    else:
        return {'content': 'Could not find the diagnostic.'}, 'stop'
    call = {'index': 0, 'id': f'synthetic_{len(results)}', 'type': 'function',
            'function': {'name': 'shell', 'arguments': json.dumps({'command': command})}}
    return {'tool_calls': [call]}, 'tool_calls'


class Meter(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.server.go:
            with self.server.go.lock:
                self.handle_request()
        else:
            self.handle_request()

    def handle_request(self):
        request = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        if self.path != '/v1/chat/completions' or request.get('model') != self.server.model or self.server.requests >= 20:
            self.refuse('unexpected_request_or_limit')
            return
        if self.server.go and self.server.go.stop:
            self.send_error(400, 'Eval stopped')
            return
        self.server.requests += 1
        results = [m['content'] for m in request['messages'] if m['role'] == 'tool']
        results = [value if isinstance(value, str) else json.dumps(value) for value in results]
        logs = [result for result in results if NOISE in result]
        if logs and self.server.first_log is None:
            log = logs[-1]
            self.server.first_log = {'bytes': len(log.encode()), 'diagnostic': DIAGNOSTIC in log,
                                     'exit_status': 'Exit code: 1' in log, 'shortened': 'TokenDefrag:' in log}
        self.server.rewritten_requests += any('TokenDefrag:' in log for log in logs)

        if self.server.go:
            self.forward_go(request)
            return

        delta, reason = mock_reply(request, results)
        def chunk(delta, finish):
            data = {'id': 'synthetic', 'object': 'chat.completion.chunk', 'created': 1, 'model': 'mock',
                    'choices': [{'index': 0, 'delta': delta, 'finish_reason': finish}]}
            return 'data: ' + json.dumps(data) + '\n\n'

        body = (chunk({'role': 'assistant', **delta}, None) + chunk({}, reason) + 'data: [DONE]\n\n').encode()
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def refuse(self, code):
        self.server.errors[code] += 1
        if self.server.go:
            self.server.go.stop = code
        self.send_error(400, 'Eval stopped')

    def forward_go(self, request):
        go = self.server.go
        request.update(temperature=0, max_tokens=min(request.get('max_tokens') or 2048, 2048),
                       stream_options={'include_usage': True})
        headers = {**go.headers, 'Content-Type': 'application/json', 'x-opencode-session': self.server.session}
        upstream = Request(f'{GO_URL}/openai/v1/chat/completions', json.dumps(request).encode(), headers)
        try:
            stop = go.check(f'{self.server.variant} before request {self.server.requests}')
            if stop:
                self.refuse(stop)
                return
            response = go.client.open(upstream, timeout=90)
        except OSError as error:
            self.refuse(f'go_http_{error.code}' if isinstance(error, HTTPError) else 'go_connection_error')
            return
        usage, done = None, False
        with response:
            self.send_response(response.status)
            self.send_header('Content-Type', response.headers['Content-Type'])
            self.end_headers()
            try:
                for line in response:
                    if line.startswith(b'data: {'):
                        payload = json.loads(line[6:])
                        if payload.get('error'):
                            go.stop = 'go_stream_error'
                        if any(c.get('finish_reason') in ('content_filter', 'error') or (c.get('delta') or {}).get('refusal')
                               for c in payload.get('choices', [])):
                            go.stop = 'go_refused_request'
                        usage = payload.get('usage') or usage
                    done |= line.strip() == b'data: [DONE]'
                    self.wfile.write(line)
            except (OSError, ValueError):
                go.stop = go.stop or 'go_stream_interrupted'
        if usage and done and 'allowance' in (usage.get('opencode') or {}):
            self.server.usage.append(usage)
            if usage.get('cost', 0) > 0 or usage['opencode'].get('billing_source') == 'balance':
                go.stop = 'go_unexpected_balance_charge'
        else:
            go.stop = go.stop or 'go_incomplete_usage'
        if go.stop:
            self.server.errors[go.stop] += 1


def run(root, binary, variant, go):
    home, project = root / 'home', root / 'project'
    config = root / 'config' / 'opencode'
    config.mkdir(parents=True)
    home.mkdir()
    project.mkdir()
    env = {'PATH': os.environ['PATH'], 'HOME': str(home), 'TOKENDEFRAG_HOME': str(root / 'tokendefrag'),
           'OPENCODE_DISABLE_AUTOUPDATE': 'true', 'OPENCODE_DISABLE_MODELS_FETCH': 'true'}
    for name in ('config', 'cache', 'data', 'state'):
        env['XDG_' + name.upper() + '_HOME'] = str(root / name)

    build, settings, counter = project / 'build.sh', project / 'settings.env', root / 'builds'
    script = build_script(counter)
    build.write_text(script)
    build.chmod(0o700)
    settings.write_text(ORIGINAL)

    with ThreadingHTTPServer(('127.0.0.1', 0), Meter) as server:
        server.daemon_threads = False  # Finish metering before reading the totals.
        server.go, server.model = go, GO_MODEL if go else 'mock'
        server.variant, server.session = variant, str(uuid4())
        server.first_log, server.usage = None, []
        server.requests = server.rewritten_requests = 0
        server.errors = Counter()
        provider = {'package': '@opencode/ai/providers/openai-compatible',
                    'settings': {'baseURL': f'http://127.0.0.1:{server.server_port}/v1', 'apiKey': 'synthetic'},
                    'models': {server.model: {'limit': {'context': 32768, 'output': 2048},
                                             'capabilities': {'tools': True, 'input': ['text'], 'output': ['text']}}}}
        model = f'eval/{server.model}'
        (config / 'opencode.json').write_text(json.dumps({'model': model, 'providers': {'eval': provider}}))
        subprocess.run([binary, 'opencode', 'install'], cwd=project, env=env, check=True, capture_output=True, timeout=30)
        if variant == 'live':
            subprocess.run([binary, 'live', 'on'], cwd=project, env=env, check=True, capture_output=True, timeout=30)
        Thread(target=server.serve_forever, daemon=True).start()
        try:
            cli = subprocess.run(['opencode', '--standalone', 'run', '--auto', '--format', 'json',
                                  '--model', model, '--title', 'Noisy build eval', PROMPT],
                                 cwd=project, env=env, capture_output=True, text=True, timeout=360 if go else 60)
        finally:
            server.shutdown()

    events = []
    for line in cli.stdout.splitlines():
        if line.startswith('{'):
            events.append(json.loads(line))
    tools = [e['part'] for e in events if e.get('type') == 'tool_use']
    last_tool = max((i for i, e in enumerate(events) if e.get('type') == 'tool_use'), default=-1)
    reply = ''.join(e.get('part', {}).get('text', '') for e in events[last_tool + 1:] if e.get('type') == 'text')
    runs = counter.read_text().splitlines() if counter.exists() else []
    files = sorted(path.name for path in project.iterdir())
    ledger = root / 'tokendefrag' / 'stats' / 'ledger.jsonl'
    records = [json.loads(line) for line in ledger.read_text().splitlines()] if ledger.is_file() else []
    checks = {'clean_exit': cli.returncode == 0 and not server.errors and not any(e.get('type') == 'error' for e in events),
              'only_expected_change': files == ['build.sh', 'settings.env'] and build.read_text() == script and settings.read_text() == FIXED,
              'diagnostic_reported': REFERENCE in reply,
              'failed_then_passed_once': runs == ['fail', 'pass'],
              'build_first': bool(tools and tools[0].get('tool') == 'shell' and tools[0].get('state', {}).get('input', {}).get('command') == './build.sh')}
    summary = {'passed': all(checks.values()), 'checks': checks, 'provider_errors': server.errors,
               'build_runs': len(runs), 'requests': server.requests,
               'rewritten_requests': server.rewritten_requests, 'first_failed_log': server.first_log,
               'ledger_errors': Counter(r['error'] for r in records if r.get('error')),
               'ledger_fallbacks': sum(bool(r.get('fallback')) for r in records)}
    if go:
        summary['usage_records'] = len(server.usage)
        summary['prompt_tokens'] = sum(u['prompt_tokens'] for u in server.usage)
        for metric in ('cache_read', 'cache_write_5m', 'cache_write_1h'):
            summary[f'{metric}_tokens'] = sum(u['opencode'].get('tokens', {}).get(metric, 0) or 0 for u in server.usage)
        summary['output_tokens'] = sum(u['completion_tokens'] for u in server.usage)
        summary['go_allowance'] = sum(u['opencode']['allowance'] or 0 for u in server.usage)
        summary['balance_cost'] = sum(u.get('cost', 0) or 0 for u in server.usage)
        if not checks['clean_exit'] or len(server.usage) != server.requests:
            go.stop = go.stop or 'incomplete_variant'
    return summary


def main():
    binary = Path(sys.argv[1]).resolve()
    go = GoAllowance() if os.environ.get('TOKENDEFRAG_EVAL_GO') == '1' else None
    shadow = live = None
    if go:
        go.stop = go.check('start', starting=True)
    with TemporaryDirectory(prefix='tokendefrag-opencode-eval-') as folder:
        root = Path(folder).resolve()
        if not go or not go.stop:
            shadow = run(root / 'shadow', binary, 'shadow', go)
        if not go or not go.stop:
            live = run(root / 'live', binary, 'live', go)
    if go:
        end_status = go.check('finish')
        go.stop = go.stop or end_status

    before, after = [(r or {}).get('first_failed_log') for r in (shadow, live)]
    shortened = bool(before and after and after['bytes'] < before['bytes'] and not before['shortened']
                     and before['diagnostic'] and after['shortened'] and after['diagnostic'] and after['exit_status'])
    complete = bool(shadow and live and not (go and go.stop))
    passed = bool(complete and shadow['passed'] and live['passed'] and shortened)
    report = {'provider': 'OpenCode Go' if go else 'scripted mock', 'model': GO_MODEL if go else 'mock',
              'shadow': shadow, 'live': live, 'complete_pair': complete, 'shortened_log_verified': shortened, 'passed': passed}
    if go:
        report.update(stop_reason=go.stop, allowance_readings=go.history)
    print(json.dumps(report, indent=2))
    return 0 if passed else 1


if __name__ == '__main__':
    sys.exit(main())
