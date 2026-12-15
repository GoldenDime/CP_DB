package academic

type Group struct {
	Number, Faculty, FacultyCode string
	Course                       int
}

type ScheduledLesson struct {
	Date, Start, End, Kind, Subject, Room string
	Teacher, TeacherName                  string
	Group                                 string
}

type Schedule struct {
	Groups  []Group
	Lessons []ScheduledLesson
}

type ImportResult struct {
	Groups, Updated, Added, Preserved, Conflicts, UnknownSlots, Unsupported int
}
