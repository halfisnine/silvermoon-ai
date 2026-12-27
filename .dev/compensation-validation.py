#!/usr/bin/env python3
"""Build/run compensation regressions on disposable databases, serially.

Uses the shared development PostgreSQL service and one temporary MySQL server.
Never connects to the application's database or Redis. Build and run are separate
so the caller can coordinate the repository's single build/test execution slot.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess
import tarfile
import tempfile
import time
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[1]
ARTIFACTS = ROOT / 'build/dev/compensation-validation'
MYSQL_IMAGE = 'mysql@sha256:539c92df902f18a8128404ed8f13ed30a5fb12ae6b0849187aafaa0e278cf7c0'
GO_IMAGE = json.loads((ROOT / '.dev/toolchains.lock.json').read_text())['go']['official']
RELEASE_COMMIT = 'b9d8b386bb44a15b9909fae14d1cc9d367147c34'
RELEASE_TAG = 'v1.0.0-rc.49-silvermoon.10'

RELEASE_PROBE = r'''package main

import (
 "bytes"
 "context"
 "fmt"
 "os"
 "slices"
 "github.com/QuantumNous/new-api/common"
 "github.com/QuantumNous/new-api/model"
 "gorm.io/gorm"
)

type indexFact struct { Name string; Columns []string; Unique bool }
type history struct {
 User model.User
 Token model.Token
 Account model.MarketingAccount
 Gifts []model.MarketingGift
 Funding []model.MarketingFunding
 Debits []model.MarketingDebit
 Allocations []model.MarketingAllocation
 Ledger []model.MarketingLedgerEntry
 Projections []model.MarketingUsageProjection
 Log []model.Log
 Indexes map[string][]indexFact
}
func must(err error) { if err!=nil { panic(err) } }
func check(ok bool, why string) { if !ok { panic(why) } }
func main() {
 check(len(os.Args)==4,"usage: release-probe seed|verify snapshot baseline|candidate")
 common.IsMasterNode=true
 common.RedisEnabled=false
 common.BatchUpdateEnabled=false
 if path:=os.Getenv("SQLITE_PATH");path!="" { common.SQLitePath=path }
 must(model.InitDB())
 primaryPath:=common.SQLitePath
 if path:=os.Getenv("COMPENSATION_SQLITE_LOG_PATH");path!="" { common.SQLitePath=path }
 must(model.InitLogDB())
 common.SQLitePath=primaryPath
 for _,db:=range []*gorm.DB{model.DB,model.LOG_DB} { pool,err:=db.DB();must(err);defer pool.Close() }
 candidate:=os.Args[3]=="candidate"
 for _,table:=range []string{"compensation_settings","compensation_records","compensation_operations","compensation_rule_changes"} { check(model.DB.Migrator().HasTable(table)==candidate,"unexpected compensation table state: "+table) }
 if os.Args[1]=="seed" {
  user:=model.User{Username:"comp-release-user",AffCode:"comp-release-user",Status:common.UserStatusEnabled,Role:common.RoleCommonUser,Group:"default",AuthVersion:1}
  token:=model.Token{Key:"disabled-release-fixture-token",Name:"disabled migration fixture",Status:common.TokenStatusEnabled,ExpiredTime:-1,RemainQuota:1000}
  must(model.WithMarketingTransaction(context.Background(),func(tx *gorm.DB)error{
   if err:=tx.Create(&user).Error;err!=nil{return err}
   if err:=tx.Create(&model.MarketingAccount{UserID:user.Id,OriginState:"verified",PaymentHistory:model.MarketingPaymentHistoryNone,PaymentHistoryEvidence:"synthetic latest-release account"}).Error;err!=nil{return err}
   token.UserId=user.Id
   if err:=tx.Create(&token).Error;err!=nil{return err}
   money:=model.MarketingMoneySnapshot{Amount:"100",QuotaPerUnit:"1",CurrencyPerUnit:"1",Currency:"CNY"}
   if _,err:=model.CreditMarketingPayment(tx,model.MarketingPaymentInput{UserID:user.Id,Kind:"online",Reference:"release-paid",PaidCents:100,PostedAt:100,Money:money});err!=nil{return err}
   money.Amount="20"
   if _,err:=model.GrantMarketingGift(tx,model.MarketingGiftInput{UserID:user.Id,Kind:"admin_gift",Reference:"release-gift",GrantedAt:100,ExpiresAt:1000,Money:money});err!=nil{return err}
   pricing,err:=common.Marshal(map[string]any{"model":"release-model","display_money":money});if err!=nil{return err}
   funding,err:=model.ReserveMarketingFunding(tx,model.MarketingReservationInput{UserID:user.Id,TokenID:token.Id,RequestReference:"release-request",QualifiedAt:200,Quota:50,PricingEvidence:string(pricing)});if err!=nil{return err}
   actual:=int64(30)
   _,err=model.SettleMarketingConsumption(tx,model.MarketingSettlementInput{UserID:user.Id,FundingID:funding.ID,Version:1,ActualQuota:&actual,Final:true,EvidenceKind:"upstream_terminal",Evidence:"original release terminal"},model.Log{UserId:user.Id,Username:user.Username,TokenId:token.Id,RequestId:"release-request",ModelName:"release-model",PromptTokens:10,CompletionTokens:0})
   return err
  }))
  must(model.LOG_DB.Create(&model.Log{UserId:user.Id,Username:user.Username,Type:model.LogTypeManage,CreatedAt:200,Content:"synthetic release history preserved",RequestId:"release-log"}).Error)
  must(model.DB.Model(&model.Token{}).Where("id = ?",token.Id).Update("status",common.TokenStatusDisabled).Error)
 }
 var got history
 must(model.DB.First(&got.User,"username = ?","comp-release-user").Error)
 must(model.DB.First(&got.Token,"user_id = ?",got.User.Id).Error)
 must(model.DB.First(&got.Account,"user_id = ?",got.User.Id).Error)
 must(model.DB.Where("user_id = ?",got.User.Id).Order("id").Find(&got.Gifts).Error)
 must(model.DB.Where("user_id = ?",got.User.Id).Order("id").Find(&got.Funding).Error)
 ids:=model.DB.Model(&model.MarketingFunding{}).Select("id").Where("user_id = ?",got.User.Id)
 must(model.DB.Where("funding_id IN (?)",ids).Order("id").Find(&got.Debits).Error)
 must(model.DB.Where("funding_id IN (?)",ids).Order("id").Find(&got.Allocations).Error)
 must(model.DB.Where("user_id = ?",got.User.Id).Order("id").Find(&got.Ledger).Error)
 must(model.DB.Where("funding_id IN (?)",ids).Order("id").Find(&got.Projections).Error)
 must(model.LOG_DB.Where("request_id = ?","release-log").Order("id").Find(&got.Log).Error)
 got.Indexes=map[string][]indexFact{}
 for _,table:=range []string{"users","tokens","marketing_v2_accounts","marketing_v2_gifts","marketing_v2_funding","marketing_v2_debits","marketing_v2_ledger","marketing_v2_usage_projections"} {
  indexes,err:=model.DB.Migrator().GetIndexes(table);must(err)
  for _,index:=range indexes { unique,_:=index.Unique();got.Indexes[table]=append(got.Indexes[table],indexFact{index.Name(),index.Columns(),unique}) }
  slices.SortFunc(got.Indexes[table],func(a,b indexFact)int{if a.Name<b.Name{return -1};if a.Name>b.Name{return 1};return 0})
 }
 data,err:=common.Marshal(got);must(err)
 if os.Args[1]=="seed" {must(os.WriteFile(os.Args[2],data,0600))} else {
  expected,err:=os.ReadFile(os.Args[2]);must(err)
  check(bytes.Equal(expected,data),"original released money, source, token, log or index facts changed")
  duplicate:=got.Funding[0];duplicate.ID=0
  check(model.DB.Create(&duplicate).Error!=nil,"original request unique index lost")
  duplicateGift:=got.Gifts[0];duplicateGift.ID=0
  check(model.DB.Create(&duplicateGift).Error!=nil,"original gift unique index lost")
 }
 if candidate {
  var settings struct{Payload string};must(model.DB.Table("compensation_settings").First(&settings).Error)
  var rule struct{Enabled bool};must(common.UnmarshalJsonStr(settings.Payload,&rule));check(!rule.Enabled,"migration enabled historical compensation")
  var count int64;must(model.DB.Table("compensation_records").Count(&count).Error);check(count==0,"migration created a payout")
 }
 fmt.Printf("COMPENSATION_RELEASE_MIGRATION mode=%s target=%s original_history_and_uniqueness=preserved separate_log_database=true\n",os.Args[1],os.Args[3])
}
'''


def run(args, **kwargs):
    return subprocess.run([str(arg) for arg in args], cwd=ROOT, check=True, **kwargs)


def build(package):
    ARTIFACTS.mkdir(parents=True, exist_ok=True)
    env = os.environ | {'DEV_IMAGE_SOURCE': 'official'}
    if package == 'release':
        baseline = ROOT / '.cache/compensation-release' / RELEASE_COMMIT
        if not (baseline / 'go.mod').is_file():
            baseline.mkdir(parents=True, exist_ok=True)
            archive = ARTIFACTS / 'release-baseline.tar'
            with archive.open('wb') as output:
                run(['git', 'archive', RELEASE_COMMIT], stdout=output)
            with tarfile.open(archive) as source:
                source.extractall(baseline, filter='data')
        current = ROOT / '.cache/compensation-release/current'
        for target, directory in (('baseline', baseline / '.dev/compensation-probe'), ('candidate', current)):
            directory.mkdir(parents=True, exist_ok=True)
            (directory / 'main.go').write_text(RELEASE_PROBE)
            if target == 'baseline':
                run([ROOT / '.dev/run', 'go', '-C', '/workspace/' + str(baseline.relative_to(ROOT)), 'build', '-o',
                     '/artifacts/compensation-validation/release-baseline', './.dev/compensation-probe'], env=env)
            else:
                run([ROOT / '.dev/run', 'go', 'build', '-o', '/artifacts/compensation-validation/release-candidate',
                     './' + str(directory.relative_to(ROOT))], env=env)
        return
    run([ROOT / '.dev/run', 'go', 'test', '-c', '-o',
         f'/artifacts/compensation-validation/{package}.test', f'./{package}'], env=env)


def matrix(package, suite="compensation"):
    binary = ARTIFACTS / ('release-candidate' if package == 'release' else f'{package}.test')
    if not binary.is_file():
        raise SystemExit('Build first: .dev/compensation-validation.py build')
    stamp = datetime.now(timezone.utc).strftime('%Y%m%d%H%M%S') + secrets.token_hex(3)
    database = ('compensation_release_' if package == 'release' else 'marketing_v2_behavior_compensation_') + stamp
    databases = [database]
    if suite == "stream-error":
        databases.append(database + "_logs")
    if package == 'release':
        databases += [database + suffix for suffix in ('_log', '_fresh', '_fresh_log')]
    mysql_name = 'silvermoon-compensation-mysql-' + stamp
    private = {}
    for line in Path('/opt/dev-services/.secrets/client.env').read_text().splitlines():
        if line.strip() and not line.lstrip().startswith('#'):
            key, value = line.split('=', 1)
            parsed = shlex.split(value)
            private[key.removeprefix('export ').strip()] = parsed[0] if parsed else ''
    pg_env = os.environ | {'PGPASSWORD': private['DEV_DB_PASSWORD']}
    user = private['DEV_DB_USER']
    mysql_password = secrets.token_hex(24)
    mysql_started = False
    pg_created = []
    ARTIFACTS.mkdir(parents=True, exist_ok=True)
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    try:
        run(['docker', 'image', 'inspect', MYSQL_IMAGE], stdout=subprocess.DEVNULL)
        for name in databases:
            run(['docker', 'exec', '-e', 'PGPASSWORD', 'dev-shared-postgres-1',
                 'psql', '-h', '127.0.0.1', '-U', user, '-d', 'postgres',
                 '-v', 'ON_ERROR_STOP=1', '-c', f'CREATE DATABASE {name}'],
                env=pg_env, stdout=subprocess.DEVNULL)
            pg_created.append(name)
        with tempfile.TemporaryDirectory(prefix='silvermoon-compensation-') as temporary:
            env_file = Path(temporary) / 'mysql.env'
            env_file.write_text(f'MYSQL_ROOT_PASSWORD={mysql_password}\nMYSQL_DATABASE={database}\n')
            env_file.chmod(0o600)
            run(['docker', 'run', '-d', '--pull=never', '--name', mysql_name,
                 '--network', 'dev-shared', '--cpus=1', '--memory=512m',
                 '--memory-swap=512m', '--tmpfs', '/var/lib/mysql',
                 '--env-file', env_file, MYSQL_IMAGE,
                 '--innodb-buffer-pool-size=64M', '--performance-schema=OFF'],
                stdout=subprocess.DEVNULL)
            mysql_started = True
            mysql_env = os.environ | {'MYSQL_PWD': mysql_password}
            deadline = time.monotonic() + 90
            while True:
                ready = subprocess.run(['docker', 'exec', '-e', 'MYSQL_PWD', mysql_name,
                                        'mysqladmin', '-h', '127.0.0.1', '-uroot', 'ping', '--silent'],
                                       env=mysql_env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                if ready.returncode == 0:
                    break
                if time.monotonic() > deadline:
                    raise RuntimeError('Temporary MySQL readiness timed out')
                time.sleep(1)
            for name in databases[1:]:
                run(['docker', 'exec', '-e', 'MYSQL_PWD', mysql_name, 'mysql', '-uroot',
                     '-e', f'CREATE DATABASE {name} CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci'],
                    env=mysql_env, stdout=subprocess.DEVNULL)
            for dialect in ('sqlite', 'mysql', 'postgres'):
                if package == 'release':
                    release_matrix(dialect, database, mysql_name, mysql_password, user, private['DEV_DB_PASSWORD'], stamp, temporary)
                    continue
                values = ['GOMAXPROCS=2', f'COMPENSATION_DIALECT={dialect}',
                          'MV2_REQUIRE_DATABASES=1',
                          f'MV2_MYSQL_DSN=root:{mysql_password}@tcp({mysql_name}:3306)/{database}?charset=utf8mb4&parseTime=true&loc=UTC',
                          f'MV2_POSTGRES_DSN=postgres://{quote(user)}:{quote(private["DEV_DB_PASSWORD"], safe="")}@dev-postgres:5432/{database}?sslmode=disable']
                network = 'dev-shared'
                test_filter = '^TestCompensation(Persistence|Process)$'
                if package == 'service':
                    test_filter = '^TestMarketingBillingSessionLifecycle$/^' + dialect + '$'
                if package == 'controller':
                    network = 'none' if dialect == 'sqlite' else 'container:' + (mysql_name if dialect == 'mysql' else 'dev-shared-postgres-1')
                    test_filter = '^TestCompensationHTTP$'
                    if suite == 'stream-error':
                        test_filter = '^Test(UpstreamProtocolFailureAccounting|ResponsesStreamOutcomesPreserveAccounting|ResponsesWebSocketAmbiguousControlErrorClosesAndSettlesOnce|ResponsesWebSocketIgnoresLateErrorForPreviousResponse)$'
                        values += [
                            f'TEST_RESPONSES_SQL_DSN=' + (f'root:{mysql_password}@tcp(127.0.0.1:3306)/{database}?charset=utf8mb4&parseTime=true&loc=UTC' if dialect == 'mysql' else f'postgres://{quote(user)}:{quote(private["DEV_DB_PASSWORD"], safe="")}@127.0.0.1:5432/{database}?sslmode=disable' if dialect == 'postgres' else ''),
                            f'TEST_RESPONSES_LOG_SQL_DSN=' + (f'root:{mysql_password}@tcp(127.0.0.1:3306)/{database}_logs?charset=utf8mb4&parseTime=true&loc=UTC' if dialect == 'mysql' else f'postgres://{quote(user)}:{quote(private["DEV_DB_PASSWORD"], safe="")}@127.0.0.1:5432/{database}_logs?sslmode=disable' if dialect == 'postgres' else '')]

                    values += [f'TEST_SECURITY_DIALECT={dialect}',
                               f'TEST_MYSQL_DSN=root:{mysql_password}@tcp(127.0.0.1:3306)/{database}?charset=utf8mb4&parseTime=true&loc=UTC',
                               f'TEST_POSTGRES_DSN=postgres://{quote(user)}:{quote(private["DEV_DB_PASSWORD"], safe="")}@127.0.0.1:5432/{database}?sslmode=disable']
                env_file = Path(temporary) / 'test.env'
                env_file.write_text('\n'.join(values) + '\n')
                env_file.chmod(0o600)
                command = ['docker', 'run', '--rm', '--pull=never', '--network', network,
                           '--cpus=2', '--memory=3g', '--memory-swap=3g', '--workdir', '/tmp',
                           '--mount', f'type=bind,source={ARTIFACTS},target=/fixtures',
                           '--env-file', env_file, '--entrypoint', f'/fixtures/{package}.test', GO_IMAGE,
                           '-test.run=' + test_filter,
                           '-test.v', '-test.count=1', '-test.timeout=180s']
                result = subprocess.run(command, cwd=ROOT, stdout=subprocess.PIPE,
                                        stderr=subprocess.STDOUT, text=True)
                output = result.stdout.replace(mysql_password, '[redacted]').replace(private['DEV_DB_PASSWORD'], '[redacted]').replace(quote(private['DEV_DB_PASSWORD'], safe=''), '[redacted]')
                log = ARTIFACTS / f'{package}-{dialect}-{stamp}.log'
                log.write_text(f'COMPENSATION_BINARY_SHA256 {digest}\n' + output)
                print(f'COMPENSATION_MATRIX package={package} engine={dialect} exit={result.returncode} log={log.relative_to(ROOT)}', flush=True)
                if package == 'controller' and dialect == 'postgres':
                    for name in sorted(set(re.findall(r'isolated database: (newapi_audit_[0-9]+)', output))):
                        run(['docker', 'exec', '-e', 'PGPASSWORD', 'dev-shared-postgres-1',
                             'psql', '-h', '127.0.0.1', '-U', user, '-d', 'postgres',
                             '-v', 'ON_ERROR_STOP=1', '-c', f'DROP DATABASE {name}'], env=pg_env, stdout=subprocess.DEVNULL)
                if result.returncode or '--- SKIP:' in output or '\nPASS\n' not in output:
                    raise RuntimeError(f'{dialect} failed; see {log.relative_to(ROOT)}')
    finally:
        if mysql_started:
            run(['docker', 'rm', '-f', mysql_name], stdout=subprocess.DEVNULL)
        for name in reversed(pg_created):
            run(['docker', 'exec', '-e', 'PGPASSWORD', 'dev-shared-postgres-1',
                 'psql', '-h', '127.0.0.1', '-U', user, '-d', 'postgres',
                 '-v', 'ON_ERROR_STOP=1', '-c', f'DROP DATABASE {name}'],
                env=pg_env, stdout=subprocess.DEVNULL)


def release_matrix(dialect, database, mysql_name, mysql_password, pg_user, pg_password, stamp, temporary):
    sequence = [('upgrade', 'baseline', 'seed'), ('upgrade', 'baseline', 'verify'),
                ('upgrade', 'candidate', 'verify'), ('upgrade', 'candidate', 'verify'),
                ('fresh', 'candidate', 'seed'), ('fresh', 'candidate', 'verify')]
    for index, (fixture, target, mode) in enumerate(sequence):
        name = database + ('_fresh' if fixture == 'fresh' else '')
        values = ['GOMAXPROCS=2', 'SQL_MAX_OPEN_CONNS=2', 'SQL_MAX_IDLE_CONNS=2']
        if dialect == 'mysql':
            values += [f'SQL_DSN=root:{mysql_password}@tcp({mysql_name}:3306)/{name}?charset=utf8mb4&parseTime=true&loc=UTC',
                       f'LOG_SQL_DSN=root:{mysql_password}@tcp({mysql_name}:3306)/{name}_log?charset=utf8mb4&parseTime=true&loc=UTC']
        elif dialect == 'postgres':
            prefix = f'postgres://{quote(pg_user)}:{quote(pg_password, safe="")}@dev-postgres:5432/'
            values += [f'SQL_DSN={prefix}{name}?sslmode=disable', f'LOG_SQL_DSN={prefix}{name}_log?sslmode=disable']
        else:
            values += [f'SQLITE_PATH=/fixtures/release-{stamp}-{fixture}.sqlite', 'SQL_DSN=local', 'LOG_SQL_DSN=local',
                       f'COMPENSATION_SQLITE_LOG_PATH=/fixtures/release-{stamp}-{fixture}-log.sqlite']
        env_file = Path(temporary) / 'release.env'
        env_file.write_text('\n'.join(values) + '\n')
        env_file.chmod(0o600)
        binary = ARTIFACTS / f'release-{target}'
        digest = hashlib.sha256(binary.read_bytes()).hexdigest()
        snapshot = f'/fixtures/release-{dialect}-{stamp}-{fixture}.json'
        command = ['docker', 'run', '--rm', '--pull=never', '--network', 'dev-shared',
                   '--cpus=2', '--memory=3g', '--memory-swap=3g', '--workdir', '/tmp',
                   '--mount', f'type=bind,source={ARTIFACTS},target=/fixtures',
                   '--env-file', env_file, '--entrypoint', f'/fixtures/release-{target}', GO_IMAGE,
                   mode, snapshot, target]
        result = subprocess.run(command, cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        output = result.stdout.replace(mysql_password, '[redacted]').replace(pg_password, '[redacted]').replace(quote(pg_password, safe=''), '[redacted]')
        log = ARTIFACTS / f'release-{dialect}-{stamp}-{index}-{fixture}-{target}.log'
        log.write_text(f'COMPENSATION_RELEASE_BASELINE tag={RELEASE_TAG} commit={RELEASE_COMMIT}\nCOMPENSATION_BINARY_SHA256 {digest}\n' + output)
        print(f'COMPENSATION_RELEASE engine={dialect} fixture={fixture} target={target} mode={mode} exit={result.returncode} log={log.relative_to(ROOT)}', flush=True)
        if result.returncode or 'COMPENSATION_RELEASE_MIGRATION' not in output:
            raise RuntimeError(f'Release migration failed; see {log.relative_to(ROOT)}')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('phase', choices=('build', 'run'))
    parser.add_argument('--package', choices=('model', 'controller', 'service', 'release'), default='model')
    parser.add_argument('--suite', choices=('compensation', 'stream-error'), default='compensation')
    args = parser.parse_args()
    build(args.package) if args.phase == 'build' else matrix(args.package, args.suite)
