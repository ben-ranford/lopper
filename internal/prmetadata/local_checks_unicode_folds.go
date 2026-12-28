// Unicode 17.0.0 full case-fold expansions (status F) from
// https://www.unicode.org/Public/17.0.0/ucd/CaseFolding.txt.
// Keep this table in step with the Go unicode package.
/*
UNICODE LICENSE V3

COPYRIGHT AND PERMISSION NOTICE

Copyright © 1991-2026 Unicode, Inc.

NOTICE TO USER: Carefully read the following legal agreement. BY
DOWNLOADING, INSTALLING, COPYING OR OTHERWISE USING DATA FILES, AND/OR
SOFTWARE, YOU UNEQUIVOCALLY ACCEPT, AND AGREE TO BE BOUND BY, ALL OF THE
TERMS AND CONDITIONS OF THIS AGREEMENT. IF YOU DO NOT AGREE, DO NOT
DOWNLOAD, INSTALL, COPY, DISTRIBUTE OR USE THE DATA FILES OR SOFTWARE.

Permission is hereby granted, free of charge, to any person obtaining a
copy of data files and any associated documentation (the "Data Files") or
software and any associated documentation (the "Software") to deal in the
Data Files or Software without restriction, including without limitation
the rights to use, copy, modify, merge, publish, distribute, and/or sell
copies of the Data Files or Software, and to permit persons to whom the
Data Files or Software are furnished to do so, provided that either (a)
this copyright and permission notice appear with all copies of the Data
Files or Software, or (b) this copyright and permission notice appear in
associated Documentation.

THE DATA FILES AND SOFTWARE ARE PROVIDED "AS IS", WITHOUT WARRANTY OF ANY
KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF
THIRD PARTY RIGHTS.

IN NO EVENT SHALL THE COPYRIGHT HOLDER OR HOLDERS INCLUDED IN THIS NOTICE
BE LIABLE FOR ANY CLAIM, OR ANY SPECIAL INDIRECT OR CONSEQUENTIAL DAMAGES,
OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS,
WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION,
ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THE DATA
FILES OR SOFTWARE.

Except as contained in this notice, the name of a copyright holder shall
not be used in advertising or otherwise to promote the sale, use or other
dealings in these Data Files or Software without prior written
authorization of the copyright holder.
*/
package prmetadata

var referenceFoldExpansions = map[rune]string{
	'\u00df': "\u0073\u0073",
	'\u0130': "\u0069\u0307",
	'\u0149': "\u02bc\u006e",
	'\u01f0': "\u006a\u030c",
	'\u0390': "\u03b9\u0308\u0301",
	'\u03b0': "\u03c5\u0308\u0301",
	'\u0587': "\u0565\u0582",
	'\u1e96': "\u0068\u0331",
	'\u1e97': "\u0074\u0308",
	'\u1e98': "\u0077\u030a",
	'\u1e99': "\u0079\u030a",
	'\u1e9a': "\u0061\u02be",
	'\u1e9e': "\u0073\u0073",
	'\u1f50': "\u03c5\u0313",
	'\u1f52': "\u03c5\u0313\u0300",
	'\u1f54': "\u03c5\u0313\u0301",
	'\u1f56': "\u03c5\u0313\u0342",
	'\u1f80': "\u1f00\u03b9",
	'\u1f81': "\u1f01\u03b9",
	'\u1f82': "\u1f02\u03b9",
	'\u1f83': "\u1f03\u03b9",
	'\u1f84': "\u1f04\u03b9",
	'\u1f85': "\u1f05\u03b9",
	'\u1f86': "\u1f06\u03b9",
	'\u1f87': "\u1f07\u03b9",
	'\u1f88': "\u1f00\u03b9",
	'\u1f89': "\u1f01\u03b9",
	'\u1f8a': "\u1f02\u03b9",
	'\u1f8b': "\u1f03\u03b9",
	'\u1f8c': "\u1f04\u03b9",
	'\u1f8d': "\u1f05\u03b9",
	'\u1f8e': "\u1f06\u03b9",
	'\u1f8f': "\u1f07\u03b9",
	'\u1f90': "\u1f20\u03b9",
	'\u1f91': "\u1f21\u03b9",
	'\u1f92': "\u1f22\u03b9",
	'\u1f93': "\u1f23\u03b9",
	'\u1f94': "\u1f24\u03b9",
	'\u1f95': "\u1f25\u03b9",
	'\u1f96': "\u1f26\u03b9",
	'\u1f97': "\u1f27\u03b9",
	'\u1f98': "\u1f20\u03b9",
	'\u1f99': "\u1f21\u03b9",
	'\u1f9a': "\u1f22\u03b9",
	'\u1f9b': "\u1f23\u03b9",
	'\u1f9c': "\u1f24\u03b9",
	'\u1f9d': "\u1f25\u03b9",
	'\u1f9e': "\u1f26\u03b9",
	'\u1f9f': "\u1f27\u03b9",
	'\u1fa0': "\u1f60\u03b9",
	'\u1fa1': "\u1f61\u03b9",
	'\u1fa2': "\u1f62\u03b9",
	'\u1fa3': "\u1f63\u03b9",
	'\u1fa4': "\u1f64\u03b9",
	'\u1fa5': "\u1f65\u03b9",
	'\u1fa6': "\u1f66\u03b9",
	'\u1fa7': "\u1f67\u03b9",
	'\u1fa8': "\u1f60\u03b9",
	'\u1fa9': "\u1f61\u03b9",
	'\u1faa': "\u1f62\u03b9",
	'\u1fab': "\u1f63\u03b9",
	'\u1fac': "\u1f64\u03b9",
	'\u1fad': "\u1f65\u03b9",
	'\u1fae': "\u1f66\u03b9",
	'\u1faf': "\u1f67\u03b9",
	'\u1fb2': "\u1f70\u03b9",
	'\u1fb3': "\u03b1\u03b9",
	'\u1fb4': "\u03ac\u03b9",
	'\u1fb6': "\u03b1\u0342",
	'\u1fb7': "\u03b1\u0342\u03b9",
	'\u1fbc': "\u03b1\u03b9",
	'\u1fc2': "\u1f74\u03b9",
	'\u1fc3': "\u03b7\u03b9",
	'\u1fc4': "\u03ae\u03b9",
	'\u1fc6': "\u03b7\u0342",
	'\u1fc7': "\u03b7\u0342\u03b9",
	'\u1fcc': "\u03b7\u03b9",
	'\u1fd2': "\u03b9\u0308\u0300",
	'\u1fd3': "\u03b9\u0308\u0301",
	'\u1fd6': "\u03b9\u0342",
	'\u1fd7': "\u03b9\u0308\u0342",
	'\u1fe2': "\u03c5\u0308\u0300",
	'\u1fe3': "\u03c5\u0308\u0301",
	'\u1fe4': "\u03c1\u0313",
	'\u1fe6': "\u03c5\u0342",
	'\u1fe7': "\u03c5\u0308\u0342",
	'\u1ff2': "\u1f7c\u03b9",
	'\u1ff3': "\u03c9\u03b9",
	'\u1ff4': "\u03ce\u03b9",
	'\u1ff6': "\u03c9\u0342",
	'\u1ff7': "\u03c9\u0342\u03b9",
	'\u1ffc': "\u03c9\u03b9",
	'\ufb00': "\u0066\u0066",
	'\ufb01': "\u0066\u0069",
	'\ufb02': "\u0066\u006c",
	'\ufb03': "\u0066\u0066\u0069",
	'\ufb04': "\u0066\u0066\u006c",
	'\ufb05': "\u0073\u0074",
	'\ufb06': "\u0073\u0074",
	'\ufb13': "\u0574\u0576",
	'\ufb14': "\u0574\u0565",
	'\ufb15': "\u0574\u056b",
	'\ufb16': "\u057e\u0576",
	'\ufb17': "\u0574\u056d",
}
