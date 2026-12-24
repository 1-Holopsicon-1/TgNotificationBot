package schedule

import "testing"

func strPtr(s string) *string { return &s }

func TestLessonLink(t *testing.T) {
	cases := []struct {
		name string
		ls   Lesson
		want string
		has  bool
	}{
		{
			name: "a_elink_priority_over_title_href",
			ls: Lesson{
				ELink: strPtr("https://e-link.example/room"),
				Auditories: []Auditory{
					{Title: `<a href="https://title.example/">📷 Webinar</a>`},
				},
			},
			want: "https://e-link.example/room",
			has:  true,
		},
		{
			name: "b1_elink_nil_title_href",
			ls: Lesson{
				ELink: nil,
				Auditories: []Auditory{
					{Title: `<a href="https://x">📷 Webinar</a>`},
				},
			},
			want: "https://x",
			has:  true,
		},
		{
			name: "b2_elink_empty_title_href",
			ls: Lesson{
				ELink: strPtr(""),
				Auditories: []Auditory{
					{Title: `<a href="https://x">📷 Webinar</a>`},
				},
			},
			want: "https://x",
			has:  true,
		},
		{
			name: "c_title_without_href",
			ls: Lesson{
				ELink: nil,
				Auditories: []Auditory{
					{Title: "📷 Webinar"},
					{Title: "Пр2507"},
				},
			},
			want: "",
			has:  false,
		},
		{
			name: "c2_no_auditories",
			ls:   Lesson{ELink: nil},
			want: "",
			has:  false,
		},
		{
			name: "c3_empty_title",
			ls: Lesson{
				Auditories: []Auditory{{Title: ""}},
			},
			want: "",
			has:  false,
		},
		{
			name: "d_multiple_auditories_first_href",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: "Пр2507"},
					{Title: `<a href="https://first.example/">first</a>`},
					{Title: `<a href="https://second.example/">second</a>`},
				},
			},
			want: "https://first.example/",
			has:  true,
		},
		{
			name: "e_single_quotes",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: `<a href='https://single.example/u'>Webinar</a>`},
				},
			},
			want: "https://single.example/u",
			has:  true,
		},
		{
			name: "e2_mixed_quotes_earliest_wins",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: `<a href='https://first.example/'>a</a> <a href="https://second.example/">b</a>`},
				},
			},
			want: "https://first.example/",
			has:  true,
		},
		{
			name: "edge_unclosed_quote",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: `<a href="https://broken.example/>no closing quote`},
				},
			},
			want: "",
			has:  false,
		},
		{
			name: "edge_empty_href_continues_to_next_auditory",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: `<a href="">empty</a>`},
					{Title: `<a href="https://next.example/">next</a>`},
				},
			},
			want: "https://next.example/",
			has:  true,
		},
		{
			name: "edge_empty_href_single_quote_continues",
			ls: Lesson{
				Auditories: []Auditory{
					{Title: `<a href=''>empty</a>`},
					{Title: `<a href='https://next.example/'>next</a>`},
				},
			},
			want: "https://next.example/",
			has:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, has := tc.ls.Link()
			if got != tc.want || has != tc.has {
				t.Errorf("Link() = (%q, %v), want (%q, %v)", got, has, tc.want, tc.has)
			}
		})
	}
}
