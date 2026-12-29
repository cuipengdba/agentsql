package chatbi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuestionFileReconciliation(t *testing.T) {
	data := []byte("id,amount,customer\r\n\r\n0012,25,\"AB\n\nCD\"\r\n,,\r\n0012,unknown,x\r\n0099,0,x\r\n\n")
	sheets, err := parseQuestionFile("data.csv", data)
	require.NoError(t, err)
	s := sheets[0]
	require.Equal(t, &sheetReview{Read: 7, Empty: 3, RiskRows: 3, Mixed: []int{2}, Leading: []int{1}}, s.Review)
	require.Equal(t, 3, s.Count)
	require.Equal(t, "0012", s.Preview[0]["id"])
	require.Equal(t, "0012", s.Preview[1]["id"])
	require.Equal(t, "AB\n\nCD", s.Preview[0]["customer"])
	require.Equal(t, s.Count+1+s.Review.Empty, s.Review.Read)
	var req FileImportRequest
	req.FilePath = "agentsql-file-123.csv"
	require.NoError(t, json.Unmarshal([]byte(`{"sheets":[{"sheetName":"Sheet1"}]}`), &req))
	req.Sheets[0].Fields = s.Fields
	results, _, err := BuildManagedFileSheets("data.csv", data, req)
	require.NoError(t, err)
	require.Len(t, results[0].Rows, 3)
	require.Equal(t, "0012", results[0].Rows[0][0])
	// Non-Q&A importers retain the original blank record.
	old, err := parseFileImport("data.csv", data)
	require.NoError(t, err)
	require.Equal(t, 4, old[0].Count)
	require.Nil(t, old[0].Review)
}
func TestQuestionFileRowsAndErrors(t *testing.T) {
	sheet, err := semanticWorkbook([][]string{{"order", "price"}, {"0012", "10"}, {"", ""}, {"0012", "N/A"}})
	require.NoError(t, err)
	ss, err := parseQuestionFile("data.xlsx", sheet)
	require.NoError(t, err)
	require.Equal(t, &sheetReview{Read: 4, Empty: 1, RiskRows: 2, Mixed: []int{2}, Leading: []int{1}}, ss[0].Review)
	require.Equal(t, 2, ss[0].Count)
	ss, err = parseQuestionFile("data.csv", []byte("id\n"+strings.Repeat("17\n", 980)+strings.Repeat("\n", 20)))
	require.NoError(t, err)
	require.Equal(t, 980, ss[0].Count)
	require.Equal(t, &sheetReview{Read: 1001, Empty: 20}, ss[0].Review)
	for input, reason := range map[string]error{"id,ID\n": errDuplicateFileHeader, "id,name\n1\n": errUnevenFileRow, "id\n" + strings.Repeat("\n", 1001): errFileImport} {
		_, err = parseQuestionFile("data.csv", []byte(input))
		require.ErrorIs(t, err, reason)
	}
}
