package restore

import (
	"io"
	"strings"
	"testing"
)

func TestFilterReaderCompatibilityStripping(t *testing.T) {
	input := strings.Join([]string{
		`/*!999999\- enable the sandbox mode */`,
		`-- MariaDB dump 10.19`,
		`SET @MYSQLDUMP_TEMP_LOG_BIN = @@SESSION.SQL_LOG_BIN;`,
		`SET @@SESSION.SQL_LOG_BIN= 0;`,
		`SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa:1-42',`,
		`'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb:1-10';`,
		`CREATE TABLE wp_posts (id INT);`,
		`/*!50001 CREATE ALGORITHM=UNDEFINED */`,
		`/*!50013 DEFINER=` + "`wp_user`" + `@` + "`%`" + ` SQL SECURITY DEFINER */`,
		`/*!50001 VIEW ` + "`v_posts`" + ` AS select id from wp_posts */;`,
		`/*!50003 CREATE*/ /*!50017 DEFINER=` + "`wp_user`" + `@` + "`localhost`" + `*/ /*!50003 TRIGGER ` + "`trg_posts`" + ` AFTER INSERT ON ` + "`wp_posts`" + ` FOR EACH ROW BEGIN END */;;`,
		`CREATE DEFINER='admin'@'10.0.%' PROCEDURE sp_demo() BEGIN SELECT 1; END;`,
		`CREATE DEFINER=root@localhost SQL SECURITY DEFINER FUNCTION fn_demo() RETURNS INT BEGIN RETURN 1; END;`,
		`-- Dump completed on 2026-12-29 10:00:00`,
		``,
	}, "\n")

	r := NewFilterReader(strings.NewReader(input), FilterOptions{
		StripDefiner:        true,
		StripMariaDBSandbox: true,
		StripGTID:           true,
	})
	outBytes, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	out := string(outBytes)

	for _, forbidden := range []string{
		`999999\- enable the sandbox mode`,
		`MYSQLDUMP_TEMP_LOG_BIN`,
		`SQL_LOG_BIN`,
		`GTID_PURGED`,
		`bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb`,
		`DEFINER=`,
		`50017`,
		`SQL SECURITY DEFINER`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("expected %q to be stripped from output:\n%s", forbidden, out)
		}
	}

	for _, required := range []string{
		`-- MariaDB dump 10.19`,
		`CREATE TABLE wp_posts (id INT);`,
		`SQL SECURITY INVOKER`,
		`/*!50003 CREATE*/ /*!50003 TRIGGER ` + "`trg_posts`",
		`CREATE PROCEDURE sp_demo() BEGIN SELECT 1; END;`,
		`CREATE SQL SECURITY INVOKER FUNCTION fn_demo() RETURNS INT BEGIN RETURN 1; END;`,
		`-- Dump completed on 2026-12-29 10:00:00`,
	} {
		if !strings.Contains(out, required) {
			t.Errorf("expected %q to remain in output:\n%s", required, out)
		}
	}
}

func TestFilterReaderPreservesMultiMegabyteSingleLineInsert(t *testing.T) {
	// >1.5 MB single-line INSERT statement must pass through untouched with no buffer overflow.
	hugePayload := strings.Repeat("zażółć gęślą jaźń 🚀 ", 60000)
	longInsert := "INSERT INTO wp_posts VALUES (1,'" + hugePayload + "');\n"
	if len(longInsert) <= 1024*1024 {
		t.Fatalf("expected test line > 1 MiB, got %d", len(longInsert))
	}

	input := "/*!999999\\- enable the sandbox mode */\n" + longInsert + "-- Dump completed on 2026-12-29 10:00:00\n"
	r := NewFilterReader(strings.NewReader(input), FilterOptions{
		StripDefiner:        true,
		StripMariaDBSandbox: true,
		StripGTID:           true,
	})
	outBytes, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll on >1 MB line failed: %v", err)
	}

	want := longInsert + "-- Dump completed on 2026-12-29 10:00:00\n"
	if string(outBytes) != want {
		t.Fatalf("output length=%d, want %d (huge single-line INSERT was altered or truncated)", len(outBytes), len(want))
	}
}

func TestFilterReaderPassthroughWhenDisabled(t *testing.T) {
	raw := strings.NewReader("/*!999999\\- enable the sandbox mode */\n")
	wrapped := NewFilterReader(raw, FilterOptions{})
	if wrapped != raw {
		t.Fatal("expected original io.Reader returned when no filter options are enabled")
	}
}
