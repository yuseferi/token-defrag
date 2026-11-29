"""Run OpenCode against a loopback mock and verify the outgoing tool result."""

import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import sys
from threading import Thread


class MockModel(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        tools = [tool['function']['name'] for tool in request.get('tools', [])]
        results = [m['content'] for m in request['messages'] if m['role'] == 'tool']
        reason = 'stop'
        delta = {'content': 'Synthetic build'}
        if results:
            self.server.condensed |= 'TokenDefrag:' in json.dumps(results[-1])
            delta = {'content': 'Build complete.'}
        elif 'shell' in tools:
            command = "awk 'BEGIN {for(i=1;i<=450;i++) print \"synthetic build log with useful diagnostic context for module processing line\",i}'"
            delta = {'tool_calls': [{'index': 0, 'id': 'demo_shell', 'type': 'function',
                                     'function': {'name': 'shell', 'arguments': json.dumps({'command': command})}}]}
            reason = 'tool_calls'

        def chunk(delta, finish):
            payload = {'id': 'demo', 'object': 'chat.completion.chunk', 'created': 1, 'model': 'mock',
                       'choices': [{'index': 0, 'delta': delta, 'finish_reason': finish}]}
            return 'data: ' + json.dumps(payload) + '\n\n'

        body = (chunk({'role': 'assistant', **delta}, None) + chunk({}, reason) + 'data: [DONE]\n\n').encode()
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def run(root):
    env = {'PATH': os.environ['PATH'], 'HOME': str(root), 'TOKENDEFRAG_HOME': os.environ['TOKENDEFRAG_HOME'],
           'OPENCODE_DISABLE_AUTOUPDATE': 'true'}
    for name in ('config', 'cache', 'data', 'state'):
        env['XDG_' + name.upper() + '_HOME'] = str(root / name)
    config = root / 'config' / 'opencode'
    config.mkdir(parents=True)
    work = root / 'project'
    work.mkdir()
    with ThreadingHTTPServer(('127.0.0.1', 0), MockModel) as server:
        server.condensed = False
        Thread(target=server.serve_forever, daemon=True).start()
        provider = {'package': '@opencode/ai/providers/openai-compatible',
                    'settings': {'baseURL': f'http://127.0.0.1:{server.server_port}/v1', 'apiKey': 'synthetic'},
                    'models': {'mock': {'limit': {'context': 64000, 'output': 8192},
                                        'capabilities': {'tools': True, 'input': ['text'], 'output': ['text']}}}}
        (config / 'opencode.json').write_text(json.dumps({'model': 'demo/mock', 'providers': {'demo': provider}}))
        try:
            for args in (['tokendefrag', 'opencode', 'install'], ['tokendefrag', 'live', 'on'],
                         ['opencode', '--standalone', 'run', '--auto', '--model', 'demo/mock', 'Run the synthetic build']):
                subprocess.run(args, cwd=work, env=env, check=True, timeout=60)
        finally:
            server.shutdown()
        if not server.condensed:
            raise SystemExit('OpenCode did not send a condensed result to the mock model')


if __name__ == '__main__':
    run(Path(sys.argv[1]).resolve())
