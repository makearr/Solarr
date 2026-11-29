package transcode

import "testing"

const loudnormOutput = `[Parsed_loudnorm_0 @ 0x1] 
{
	"input_i" : "-27.61",
	"input_tp" : "-4.47",
	"input_lra" : "8.06",
	"input_thresh" : "-39.20",
	"output_i" : "-16.58",
	"output_tp" : "-1.50",
	"output_lra" : "7.90",
	"output_thresh" : "-27.71",
	"normalization_type" : "dynamic",
	"target_offset" : "0.58"
}
`

func TestParseLoudnorm_ReadsTheMeasurementsOfTheLastBlock(t *testing.T) {
	got, err := ParseLoudnorm("size=N/A time=00:03:20\n" + loudnormOutput)
	want := Loudness{InputI: -27.61, InputTP: -4.47, InputLRA: 8.06, InputThresh: -39.20, TargetOffset: 0.58}
	if err != nil || got != want {
		t.Errorf("measured = %+v (%v), want %+v", got, err, want)
	}
	if _, err := ParseLoudnorm("no json here"); err == nil {
		t.Error("output without measurements was accepted")
	}
	if _, err := ParseLoudnorm(`{"input_i" : "-inf"}`); err == nil {
		t.Error("an incomplete block was accepted")
	}
}

func TestLoudness_LinearOnlyWhenTheTargetsAreReachableElseDynamic(t *testing.T) {
	base := "loudnorm=I=-16:TP=-1.5:LRA=11"
	measured := Loudness{InputI: -27.61, InputTP: -14.2, InputLRA: 8.06, InputThresh: -39.2, TargetOffset: 0.58}
	got, linear := measured.Linear(base)
	want := "loudnorm=I=-16:TP=-1.5:LRA=11:measured_I=-27.61:measured_LRA=8.06:measured_TP=-14.20:measured_thresh=-39.20:offset=0.58:linear=true"
	if !linear || got != want {
		t.Errorf("linear = %q, %v; want %q", got, linear, want)
	}
	wide := measured
	wide.InputLRA = 14
	if _, linear := wide.Linear(base); linear {
		t.Error("a track wider than the target range was normalised linearly")
	}
	hot := measured
	hot.InputTP = -10
	if _, linear := hot.Linear(base); linear {
		t.Error("a gain that pushes the peak over the ceiling was normalised linearly")
	}
	if _, linear := measured.Linear("dynaudnorm=f=250"); linear {
		t.Error("an expression that is not loudnorm was given measured values")
	}
}
