import type { Component } from "solid-js";

export const TimetableHeader: Component = () => (
  <div class="timetable-header" role="row">
    <span class="timetable-hcell timetable-h-num" role="columnheader">
      序号
    </span>
    <span class="timetable-hcell" role="columnheader">
      服务
    </span>
    <span class="timetable-hcell timetable-h-amt" role="columnheader">
      金额
    </span>
    <span class="timetable-hcell" role="columnheader">
      账单周期
    </span>
    <span class="timetable-hcell" role="columnheader">
      状态
    </span>
    <span class="timetable-hcell" role="columnheader">
      额度
    </span>
    <span class="timetable-hcell" role="columnheader">
      操作
    </span>
  </div>
);
