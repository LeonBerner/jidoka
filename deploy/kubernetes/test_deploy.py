import copy
import http.server
import importlib.util
import json
import os
import re
import subprocess
import sqlite3
import contextlib
import io
import tempfile
import threading
import unittest
from unittest.mock import patch
from pathlib import Path

spec=importlib.util.spec_from_file_location('gke_deploy',Path(__file__).with_name('deploy.py'))
deploy=importlib.util.module_from_spec(spec)
spec.loader.exec_module(deploy)
IMAGE='registry/image@sha256:'+'a'*64
REVISION='a'*40
STATE={'version':REVISION,'jobs':{'j_1':'pr_ready'},'active_runs':0}
RUNNER_CONFIG='control_plane: http://x\n\nkubernetes:\n  image: "old@sha256:'+'b'*64+'"\n  secret: keep-me\n'


class FakeDeployment(deploy.Deployment):
    def __init__(self, fail=None):
        super().__init__('test'); self.calls=[]; self.fail=fail
    def status(self):return copy.deepcopy(STATE)
    def get(self,*args,**kwargs):return {'data':{'runner.yaml':RUNNER_CONFIG},'spec':{'replicas':1,'strategy':{'type':'Recreate'},'template':{'spec':{'containers':[{'image':IMAGE}]}}}}
    def no_runners(self):self.calls.append(('no_runners',))
    def k(self,*args,**kwargs):
        self.calls.append(args)
        if self.fail and self.fail(args,kwargs):raise RuntimeError('injected failure')
        return ''


class DeploymentTests(unittest.TestCase):
    def test_active_work_prevents_any_mutation(self):
        fake=FakeDeployment(); active=copy.deepcopy(STATE); active['active_runs']=1
        fake.status=lambda:active
        with self.assertRaises(RuntimeError):fake.run(IMAGE,IMAGE,REVISION,'unused')
        self.assertEqual(fake.calls,[])

    def test_saved_jobs_must_survive_and_new_ones_are_allowed(self):
        after=copy.deepcopy(STATE);after['jobs']={}
        with self.assertRaises(RuntimeError):deploy.preserved(STATE,after)
        after=copy.deepcopy(STATE);after['jobs']['j_2']='working'
        deploy.preserved(STATE,after)

    def test_snapshot_failure_never_changes_images_or_restarts_owner(self):
        fake=FakeDeployment(lambda args,kw:args[0]=='wait' and any('volumesnapshot/' in a for a in args))
        with self.assertRaises(RuntimeError):fake.run(IMAGE,IMAGE,'a'*40,'unused')
        self.assertTrue(any(c[:2]==('delete','pod') for c in fake.calls))
        self.assertFalse(any(c[:2]==('set','image') for c in fake.calls))
        self.assertFalse(any('--replicas=1' in c for c in fake.calls))
        self.assertFalse(any(c[:1]==('patch',) for c in fake.calls))

    def test_backup_completes_before_configuration_and_rollout(self):
        fake=FakeDeployment()
        with tempfile.TemporaryDirectory() as temp:
            output=Path(temp)/'release.json'
            with contextlib.redirect_stdout(io.StringIO()):fake.run(IMAGE,'runner@sha256:'+'c'*64,REVISION,output)
            self.assertEqual(json.loads(output.read_text())['jobs_preserved'],1)
        calls=fake.calls
        backup=next(i for i,c in enumerate(calls) if deploy.BACKUP in c)
        ready=next(i for i,c in enumerate(calls) if any('volumesnapshot/' in a for a in c))
        delete=next(i for i,c in enumerate(calls) if c[:2]==('delete','pod'))
        config=next(i for i,c in enumerate(calls) if c[:1]==('patch',))
        restart=next(i for i,c in enumerate(calls) if '--replicas=1' in c)
        self.assertLess(backup,ready);self.assertLess(ready,delete);self.assertLess(delete,config);self.assertLess(config,restart)
        self.assertIn('runner@sha256:'+'c'*64,calls[config][4])

    def test_runner_stops_first_and_starts_last(self):
        fake=FakeDeployment()
        with tempfile.TemporaryDirectory() as temp, contextlib.redirect_stdout(io.StringIO()):
            fake.run(IMAGE,IMAGE,REVISION,Path(temp)/'release.json')
        scales=[c for c in fake.calls if c[0]=='scale']
        self.assertEqual([c[1] for c in scales],['deployment/tsune-runner','deployment/tsune-control-plane','deployment/tsune-control-plane','deployment/tsune-runner'])
        self.assertIn(('set','image','deployment/tsune-runner','runner='+IMAGE),fake.calls)

    def test_post_start_failures_stop_unverified_owner(self):
        for phase in ['rollout','history','runner']:
            fake=FakeDeployment()
            original_k=fake.k
            def k(*args, **kwargs):
                if phase=='rollout' and args[:3]==('rollout','status','deployment/tsune-control-plane'):
                    raise RuntimeError('rollout timed out')
                if phase=='runner' and args[:3]==('rollout','status','deployment/tsune-runner'):
                    raise RuntimeError('runner rollout timed out')
                return original_k(*args, **kwargs)
            fake.k=k
            if phase=='history':
                changed=copy.deepcopy(STATE); changed['jobs']={}
                states=iter([copy.deepcopy(STATE), changed]); fake.status=lambda: next(states)
            with tempfile.TemporaryDirectory() as temp:
                output=Path(temp)/'release.json'
                with self.assertRaises(RuntimeError):fake.run(IMAGE,IMAGE,REVISION,output)
                self.assertFalse(output.exists())
            self.assertEqual(fake.calls[-2:],[('scale','deployment/tsune-runner','--replicas=0'),('scale','deployment/tsune-control-plane','--replicas=0')])

    def test_wrong_version_never_counts_as_deployed(self):
        fake=FakeDeployment()
        old=copy.deepcopy(STATE);old['version']='old'
        fake.status=lambda:old
        with patch.object(deploy.time,'monotonic',side_effect=[0,1000]+[2000]*5), patch.object(deploy.time,'time',return_value=1):
            with tempfile.TemporaryDirectory() as temp:
                with self.assertRaises(RuntimeError):fake.run(IMAGE,IMAGE,REVISION,Path(temp)/'release.json')

    def test_operator_snapshot_requires_ready_without_granting_cluster_access(self):
        fake=FakeDeployment();fake.snapshot_backend='gcloud'
        def get(kind,name):
            if kind=='pvc':return {'spec':{'volumeName':'disk-pv'}}
            return {'spec':{'csi':{'driver':'pd.csi.storage.gke.io','volumeHandle':'projects/test/zones/europe-west2-b/disks/state'}}}
        fake.get=get
        with patch.object(deploy.subprocess,'run') as run, patch.object(deploy.subprocess,'check_output',return_value='CREATING'):
            with self.assertRaises(RuntimeError):fake.snapshot('backup')
            self.assertEqual(run.call_args.args[0][:4],['gcloud','compute','disks','snapshot'])
        self.assertEqual(fake.calls,[])

    def test_the_scripts_read_the_database_the_control_plane_writes(self):
        repo=Path(__file__).resolve().parents[2]
        dockerfile=(repo/'deploy/kubernetes/control-plane.Dockerfile').read_text()
        config_dir=re.search(r'CMD \["start", "--config=(/[^"]*)/config\.yaml"\]',dockerfile).group(1)
        source=(repo/'internal/config/config.go').read_text()
        state_dir=re.search(r'StateDir\s*=\s*"([^"]+)"',source).group(1)
        default=re.search(r'defaultDatabase\s*=\s*StateDir \+ "([^"]+)"',source).group(1)
        self.assertEqual(deploy.DATABASE,state_dir+default)
        self.assertEqual(config_dir,'/var/lib/tsune')
        self.assertIn("pathlib.Path('"+config_dir+'/'+deploy.DATABASE+"')",deploy.STATUS)
        self.assertIn("root=pathlib.Path('"+config_dir+"')",deploy.BACKUP)
        self.assertIn("source_path=root/'"+deploy.DATABASE+"'",deploy.BACKUP)

    def test_backup_copies_the_database_without_mutating_source(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            (root/deploy.DATABASE).parent.mkdir()
            with sqlite3.connect(root/deploy.DATABASE) as db:
                db.execute('create table jobs(id text)');db.execute("insert into jobs values ('preserved')")
            result=subprocess.run(['python3','-c',deploy.BACKUP.replace('/var/lib/tsune',temp),'release','{}'],capture_output=True,text=True)
            self.assertEqual(result.returncode,0,result.stderr)
            with sqlite3.connect(root/'deployments/release/jobs.db') as backup:
                self.assertEqual(backup.execute('select id from jobs').fetchone(),('preserved',))
            self.assertEqual([p.name for p in (root/deploy.DATABASE).parent.glob('*.db')],['jobs.db'])

    def test_status_reads_jobs_and_active_runs(self):
        with tempfile.TemporaryDirectory() as temp:
            (Path(temp)/deploy.DATABASE).parent.mkdir()
            with sqlite3.connect(Path(temp)/deploy.DATABASE) as db:
                db.execute('create table jobs(id text,state text)');db.execute("insert into jobs values ('j_1','done')")
                db.execute('create table runs(status text)');db.executemany('insert into runs values (?)',[('running',),('queued',),('succeeded',)])
            result=subprocess.run(['python3','-c',deploy.STATUS.replace('/var/lib/tsune',temp).replace('127.0.0.1:7341','127.0.0.1:1')],capture_output=True,text=True)
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertEqual(json.loads(result.stdout),{'version':None,'jobs':{'j_1':'done'},'active_runs':2})

    def test_status_with_no_database_is_empty(self):
        with tempfile.TemporaryDirectory() as temp:
            result=subprocess.run(['python3','-c',deploy.STATUS.replace('/var/lib/tsune',temp).replace('127.0.0.1:7341','127.0.0.1:1')],capture_output=True,text=True)
            self.assertEqual(json.loads(result.stdout),{'version':None,'jobs':{},'active_runs':0})

    def test_status_reads_the_version_from_the_program_only_while_the_server_answers(self):
        class Health(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200 if self.path=='/healthz' else 404);self.end_headers();self.wfile.write(b'{"ok":true}')
            def log_message(self,*args):pass
        with tempfile.TemporaryDirectory() as temp, http.server.HTTPServer(('127.0.0.1',0),Health) as server:
            threading.Thread(target=server.serve_forever,daemon=True).start()
            self.addCleanup(server.shutdown)
            program=Path(temp)/'tsune'
            program.write_text('#!/bin/sh\n[ "$*" = version ] && echo '+REVISION+'\n');program.chmod(0o755)
            for port,version in [(server.server_port,REVISION),(1,None)]:
                script=deploy.STATUS.replace('/var/lib/tsune',temp).replace('127.0.0.1:7341','127.0.0.1:'+str(port))
                result=subprocess.run(['python3','-c',script],capture_output=True,text=True,env={**os.environ,'PATH':temp+os.pathsep+os.environ['PATH']})
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertEqual(json.loads(result.stdout)['version'],version)

    def test_runner_config_update_changes_only_the_image(self):
        updated=deploy.with_runner_image(RUNNER_CONFIG,IMAGE)
        self.assertIn('  image: '+json.dumps(IMAGE),updated);self.assertIn('  secret: keep-me',updated)
        with self.assertRaises(ValueError):deploy.with_runner_image('kubernetes:\n  secret: x\n',IMAGE)

    def test_tags_and_malformed_revisions_never_reach_cluster(self):
        fake=FakeDeployment()
        for image,revision in [('registry/image:latest','a'*40),(IMAGE,'main')]:
            with self.assertRaises(ValueError):fake.run(image,IMAGE,revision,'unused')
        self.assertEqual(fake.calls,[])

    def test_each_pod_with_the_state_leaves_the_modes_of_its_files_alone(self):
        manifest=Path(__file__).with_name('control-plane')/'resources.yaml'
        pods={d for d in manifest.read_text().split('\n---\n') if 'claimName: tsune-state' in d}
        self.assertEqual(len(pods),1)
        for pod in pods:
            security=re.search(r'(?m)^      securityContext:\n((?:        .*\n)+)',pod).group(1)
            self.assertIn('        fsGroup: 1000\n',security)
            self.assertIn('        fsGroupChangePolicy: OnRootMismatch\n',security)

        class Recorded(FakeDeployment):
            created=[]
            def k(self,*args,**kwargs):
                if args[:1]==('create',):self.created.append(kwargs['data'])
                return super().k(*args,**kwargs)
        fake=Recorded()
        with tempfile.TemporaryDirectory() as temp, contextlib.redirect_stdout(io.StringIO()):
            fake.run(IMAGE,'runner@sha256:'+'c'*64,REVISION,Path(temp)/'release.json')
        with_state=[d for d in fake.created if d['kind']=='Pod' and 'tsune-state' in json.dumps(d)]
        self.assertEqual(len(with_state),1)
        security=with_state[0]['spec']['securityContext']
        self.assertEqual((security['fsGroup'],security.get('fsGroupChangePolicy')),(1000,'OnRootMismatch'))


class ImageTests(unittest.TestCase):
    repo=Path(__file__).resolve().parents[2]

    def test_every_image_we_build_starts_from_a_digest(self):
        dockerfiles=[self.repo/'deploy/docker/Dockerfile',self.repo/'deploy/kubernetes/control-plane.Dockerfile']
        for dockerfile in dockerfiles:
            stages=set()
            for line in re.findall(r'(?m)^FROM .*$',dockerfile.read_text()):
                stage=re.fullmatch(r'FROM (\S+)( AS \S+)?',line)
                if stage and stage.group(1) in stages:
                    continue
                self.assertRegex(line,r'^FROM (--platform=\S+ )?\S+:\S+@sha256:[0-9a-f]{64}( AS \S+)?$',dockerfile.name)
                if ' AS ' in line:
                    stages.add(line.rsplit(' AS ',1)[1])

    def test_the_runner_installs_the_agent_clis_from_the_lockfile(self):
        dockerfile=(self.repo/'deploy/docker/Dockerfile').read_text()
        self.assertIn('npm ci',dockerfile)
        self.assertNotRegex(dockerfile,r'npm (install|i)\b')
        lock=json.loads((self.repo/'deploy/kubernetes/agent-clis/package-lock.json').read_text())
        manifest=json.loads((self.repo/'deploy/kubernetes/agent-clis/package.json').read_text())
        self.assertEqual(lock['packages']['']['dependencies'],manifest['dependencies'])
        for name,version in manifest['dependencies'].items():
            self.assertRegex(version,r'^\d+\.\d+\.\d+$',name)
        for path,package in lock['packages'].items():
            if path:self.assertTrue(package.get('integrity','').startswith('sha512-'),path)

if __name__=='__main__':unittest.main()
