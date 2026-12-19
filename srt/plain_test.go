package srt

import "testing"

func TestPlain(t *testing.T) {
	in := "1\r\n00:00:01,000 --> 00:00:02,000\r\n<i>kurzíva</i> <font color=\"#ff0\">žlutě</font> {\\an8}{\\i1}nahoře{\\i0}\r\n<B>a < b > c</B> & 3 <4 </i><c.yellow>vtt</c> <v Bob>ahoj <Ahoj> <br>\r\n<lang cs>česky</lang> <00:01.500>ka<01:02:03.250>ra <1:2.3>\r\n"
	want := "1\r\n00:00:01,000 --> 00:00:02,000\r\nkurzíva žlutě nahoře\r\na < b > c & 3 <4 vtt ahoj <Ahoj> <br>\r\nčesky kara <1:2.3>\r\n"
	if got := string(Plain([]byte(in))); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
