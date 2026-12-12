package integration

import (
 "context"
 "errors"
 "strings"
 "testing"
 "time"
)

func TestSelfShipDefaultsToDistributedAndExplicitGitVerseIsException(t *testing.T) {
 for _, tc := range []struct { name, evidence, want string }{
  {"default", "", "distributed"},
  {"explicit_gitverse", "gitverse", "gitverse"},
 } {
  t.Run(tc.name, func(t *testing.T) {
   in := IntegrationShipInput{Path:"/root/repos/mcpshka", Branch:"candidate", Commit:strings.Repeat("a",40), AdminSessionID:"admin", Evidence:tc.evidence}
   provider := ""
   _, err := Step(context.Background(), Env{Now:time.Now}, in, func(_ context.Context, tool string, args map[string]any) (map[string]any,error) {
    switch tool {
    case "integration_status": return map[string]any{"found":true,"item":map[string]any{"request":map[string]any{"commit":in.Commit}}},nil
    case "forge_ci": if provider == "" { provider = args["provider"].(string) }; return map[string]any{"id":"job"},nil
    case "job_wait": return map[string]any{},nil
    case "job_output": return map[string]any{"text":`{"state":"RUNNING"}`},nil
    }
    return nil,errors.New("unexpected tool "+tool)
   })
   if err != nil || provider != tc.want { t.Fatalf("provider=%q err=%v",provider,err) }
  })
 }
}

func TestSelfShipDefaultNeverFallsBackToModule(t *testing.T) {
 in := IntegrationShipInput{Path:"/root/repos/mcpshka", Branch:"candidate", Commit:strings.Repeat("a",40), AdminSessionID:"admin"}
 out, err := Step(context.Background(), Env{Now:time.Now}, in, func(_ context.Context, tool string, args map[string]any) (map[string]any,error) {
  switch tool {
  case "integration_status": return map[string]any{"found":true,"item":map[string]any{"request":map[string]any{"commit":in.Commit}}},nil
  case "forge_ci":
   if args["provider"] != "distributed" || args["mode"] != "publish" { t.Fatal(args) }
   return map[string]any{"id":"job"},nil
  case "job_wait": return map[string]any{},nil
  case "job_output": return map[string]any{"text":`{"state":"MODULE_REQUIRED"}`},nil
  case "integration_test_prepare": t.Fatal("H96 fallback attempted")
  }
  return nil,errors.New("unexpected tool "+tool)
 })
 if err != nil || out.Stage != "CI_HOLD" { t.Fatalf("out=%+v err=%v",out,err) }
}
