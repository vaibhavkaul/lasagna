package boxlog

import "testing"

func TestReadKeepsTheLatestCommand(t *testing.T) {
	t.Setenv("LASAGNA_HOME", t.TempDir())
	f, err := Begin("w-1", "./gradlew build")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("old output\n")
	End(f, 1)
	f, _ = Begin("w-1", "./gradlew test")
	f.WriteString("> Task :compileKotlin\n> Task :test\n")
	got, err := Read("w-1", 1<<10)
	if err != nil || got.Command != "./gradlew test" || got.Exit != nil || got.Text != "> Task :compileKotlin\n> Task :test" {
		t.Fatalf("while running: %+v %v", got, err)
	}
	End(f, 0)
	got, _ = Read("w-1", 1<<10)
	if got.Exit == nil || *got.Exit != 0 || got.Text != "> Task :compileKotlin\n> Task :test" {
		t.Fatalf("after: %+v", got)
	}
}
