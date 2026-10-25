package dockerlogs

import (
 "context"
 "io"
 "strings"
 "testing"
 "time"
)

func TestBoundedPagesAndFilters(t *testing.T) {
 stamp := time.Now().UTC().Format(time.RFC3339Nano)+" "
 stdout := stamp+"ERROR [homeassistant.core] "+strings.Repeat("x",100000)+"\n"+stamp+"INFO [other] ignore\n"+stamp+"ERROR [homeassistant.core] second\n"
 run := func(_ context.Context, args []string, out, errOut io.Writer) error { _,err:=io.WriteString(out,stdout); return err }
 q := Query{Container:"homeassistant",Component:"homeassistant.core",Level:"ERROR",Lines:1,MaxBytes:8192}
 first,err:=Read(context.Background(),q,run)
 if err!=nil || len(first.Lines)!=1 || len(first.Lines[0])>MaxRecordBytes || !first.Truncated || first.NextCursor=="" { t.Fatalf("first: %+v %v",first,err) }
 q.Cursor=first.NextCursor
 second,err:=Read(context.Background(),q,run)
 if err!=nil || len(second.Lines)!=1 || !strings.Contains(second.Lines[0],"second") { t.Fatalf("second: %+v %v",second,err) }
 q.Component="other"
 if _,err:=Read(context.Background(),q,run);err==nil { t.Fatal("cursor allowed different filter") }
}

func TestStreamsResumeIndependently(t *testing.T) {
 stamp:=time.Now().UTC().Format(time.RFC3339Nano)+" "
 reverse:=false
 run:=func(_ context.Context,_ []string,out,stderr io.Writer)error{
  if reverse {io.WriteString(stderr,stamp+"ERROR stderr\n");io.WriteString(out,stamp+"INFO stdout\n")}else{io.WriteString(out,stamp+"INFO stdout\n");io.WriteString(stderr,stamp+"ERROR stderr\n")};return nil
 }
 q:=Query{Container:"demo",Lines:1}
 a,err:=Read(context.Background(),q,run);if err!=nil{t.Fatal(err)}
 reverse=true;q.Cursor=a.NextCursor
 b,err:=Read(context.Background(),q,run)
 if err!=nil || len(b.Lines)!=1 || a.Lines[0]==b.Lines[0]{t.Fatalf("lost/duplicate stream: %+v %+v %v",a,b,err)}
}
