import subprocess,sys
p='internal/controller/config_signin.go'; o=open(p).read()
B=[('time rewritten','answered.AskedAt = last.AskedAt','_ = last'),
('reference passes','case render.WholeReference(string(value)):','case false:'),
('empty passes','case strings.TrimSpace(string(value)) == "":','case false:'),
('not text passes','case !utf8.Valid(value):','case false:'),
('always asked','if last.Observed != observed {\n\t\treturn false, 0','if true {\n\t\treturn false, 0'),
('never re-asked','if last.Observed != observed {','if false {'),
('generation ignored','last.ObservedGeneration != generation || ',''),
('refusal for ever','return left > 0, max(left, 0)','return true, max(left, 0)'),
('store not looked at','return kept[name] != engine.TokenLogin(render.TokenOperator)','return false && kept[name] == name'),
('unanswered as refused','answer.StatusCode == http.StatusBadGateway && answer','answer.StatusCode == 1 && answer'),
('before the revision','if run.applied.kind != appliedInRevision {','if false {'),
('missing Secret ignored','s.unread = fmt.Sprintf("%s: Secret %s does not exist.", g.Field, g.Key.Name)',''),
]
bad=0
for n,a,b in B:
    assert o.count(a)==1,(n,o.count(a))
    open(p,'w').write(o.replace(a,b))
    r=subprocess.run('go test ./internal/controller/ -run "TestACredential|TestARefused|TestAValueThat|TestCredentialsWait"',shell=True,capture_output=True,text=True)
    out=r.stdout+r.stderr
    print(n,'BUILD' if 'build failed' in out else 'red' if r.returncode else 'GREEN',flush=True)
    if 'build failed' in out: print(out[:400])
open(p,'w').write(o)
